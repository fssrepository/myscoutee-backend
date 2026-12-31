package service

import (
	"errors"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/fssrepository/myscoutee-backend/go/common/delivery"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	changes "github.com/fssrepository/myscoutee-base/server/go/common/config/mongo"
	"github.com/fssrepository/myscoutee-base/server/go/domain/media/document"
	media "github.com/fssrepository/myscoutee-base/server/go/domain/media/service"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
)

func retryWorker(t *testing.T) *delivery.OutboundRetryWorker {
	t.Helper()
	t.Setenv("OUTBOUND_RETRY_INITIAL_DELAY_MS", "100")
	t.Setenv("OUTBOUND_RETRY_MAX_WORKERS", "1")
	w, err := delivery.NewWorker(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestRegisterDeletionRetriesRequiresIndexes(t *testing.T) {
	for _, fail := range []bool{true, false} {
		reply := testdb.Written(1)
		if fail {
			reply = testdb.Failure()
		}
		db := testdb.Offline(t, reply)
		worker := media.MediaDeletionWorker{Registry: &jobs.NotificationRuleRegistry{DB: db.DB}}
		err := RegisterRetries(retryWorker(t), &changes.Changes{}, worker)
		if (err != nil) != fail || len(db.Commands) != 1 || db.Commands[0].Lookup("createIndexes").StringValue() != "mediaDeletionRetries" {
			t.Fatal(err, db.Commands)
		}
	}
}

// An empty due query must not contact storage.
type unusedStore struct{ media.ObjectStore }

func TestRetryChecksAllDeletionOutcomes(t *testing.T) {
	const collection = document.MediaDeletions
	d := deletionRetries{}
	task := delivery.OutboundRetryTask{Request: bson.M{}}
	if err := d.retry(t.Context(), &task); !errors.Is(err, delivery.PermanentFailure) {
		t.Fatal(err)
	}
	task.Request["batch"] = "batch"
	if err := d.retry(t.Context(), &task); err == nil {
		t.Fatal("storage unavailable")
	}
	for _, tc := range []struct {
		name      string
		remaining bson.D
		want      string
	}{
		{"lookup failure", testdb.Failure(), "write denied"},
		{"pending retry", testdb.Rows(collection, bson.M{"status": "failed"}, bson.M{"status": "retry"}), "media deletion incomplete"},
		{"in progress", testdb.Rows(collection, bson.M{"status": "processing"}), "media deletion incomplete"},
		{"exhausted", testdb.Rows(collection, bson.M{"status": "failed"}), delivery.PermanentFailure.Error()},
		{"done", testdb.Rows(collection, bson.M{"status": "completed"}), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, testdb.Written(0), testdb.Rows(collection), tc.remaining)
			d := deletionRetries{MediaDeletionProcessor: media.MediaDeletionProcessor{DB: db.DB, Store: unusedStore{}}}
			task := delivery.OutboundRetryTask{Request: bson.M{"batch": "batch", "baseGroupId": "scope"}}
			err := d.retry(t.Context(), &task)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatal(err)
			}
			filter := db.Commands[1].Lookup("filter").Document()
			if filter.Lookup("baseGroupId").StringValue() != "scope" || filter.Lookup("retryTaskId").StringValue() != "batch" || db.Commands[2].Lookup("filter", "retryTaskId").StringValue() != "batch" {
				t.Fatal(db.Commands)
			}
		})
	}
}

func TestTerminalFailureClearsOnlyOutstandingClaims(t *testing.T) {
	db := testdb.Offline(t, testdb.Written(1))
	d := deletionRetries{MediaDeletionProcessor: media.MediaDeletionProcessor{DB: db.DB}}
	task := delivery.OutboundRetryTask{Status: "retry", LastError: "denied"}
	if err := d.outcome(t.Context(), &task); err != nil {
		t.Fatal(err)
	}
	task.Status = "failed"
	if err := d.outcome(t.Context(), &task); !errors.Is(err, delivery.PermanentFailure) {
		t.Fatal(err)
	}
	task.Request = bson.M{"batch": "batch"}
	if err := d.outcome(t.Context(), &task); err != nil {
		t.Fatal(err)
	}
	update := db.Commands[0].Lookup("updates", "0").Document()
	if update.Lookup("q", "retryTaskId").StringValue() != "batch" || update.Lookup("q", "status", "$in", "1").StringValue() != "processing" || update.Lookup("u", "$set", "lastError").StringValue() != "denied" || update.Lookup("u", "$unset", "claim").IsZero() {
		t.Fatal(update)
	}
}

func TestDeletionHandoffUsesOneRetryPerBatch(t *testing.T) {
	const c = document.MediaDeletions
	write, fail := testdb.Written(1), testdb.Failure()
	batch := testdb.Rows(c, bson.M{"retryTaskId": "batch", "attempts": 1, "baseGroupId": "scope", "retryJobStartedAtIso": "start"}, bson.M{"retryTaskId": "batch", "attempts": 2})
	legacy := testdb.Rows(c, bson.M{"_id": "old"})
	absent := testdb.Rows("mediaDeletionRetries")
	empty := testdb.Rows(c)
	wake := time.Unix(12345, 0)
	for _, tc := range []struct {
		name  string
		steps []bson.D
		fail  bool
		next  time.Time
	}{
		{"reset expired", []bson.D{fail}, true, time.Time{}},
		{"exhaust expired", []bson.D{write, fail}, true, time.Time{}},
		{"read retry", []bson.D{write, write, fail}, true, time.Time{}},
		{"assign legacy ID", []bson.D{write, write, legacy, fail}, true, time.Time{}},
		{"check queue", []bson.D{write, write, batch, fail}, true, time.Time{}},
		{"insert failed", []bson.D{write, write, batch, absent, fail}, true, time.Time{}},
		{"next lookup", []bson.D{write, write, empty, fail}, true, time.Time{}},
		{"already queued", []bson.D{write, write, batch, testdb.Rows("mediaDeletionRetries", bson.M{"_id": "batch"}), empty}, false, time.Time{}},
		{"legacy", []bson.D{write, write, legacy, write, absent, write, write, testdb.Rows(c, bson.M{})}, false, time.Time{}},
		{"scheduled", []bson.D{write, write, batch, absent, write, write, testdb.Rows(c, bson.M{"nextAttemptAt": wake})}, false, wake},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, append([]bson.D{write}, tc.steps...)...)
			queue, err := retryWorker(t).Register(&changes.Changes{}, &jobs.NotificationRuleRegistry{DB: db.DB}, "mediaDeletionRetries", media.DeletionJob, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			d := deletionRetries{MediaDeletionProcessor: media.MediaDeletionProcessor{DB: db.DB}, queue: queue}
			next, err := d.handoffFailures(t.Context())
			if (err != nil) != tc.fail || !next.Equal(tc.next) || len(db.Commands) != len(tc.steps)+1 {
				t.Fatal(next, err, db.Commands)
			}
			switch tc.name {
			case "scheduled":
				doc := db.Commands[5].Lookup("updates", "0", "u", "$setOnInsert").Document()
				if doc.Lookup("request", "batch").StringValue() != "batch" || doc.Lookup("request", "baseGroupId").StringValue() != "scope" || doc.Lookup("attemptCount").AsInt64() != 2 || doc.Lookup("jobs", "0", "startedAtIso").StringValue() != "start" {
					t.Fatal(doc)
				}
			case "legacy":
				id := db.Commands[4].Lookup("updates", "0", "u", "$set", "retryTaskId").StringValue()
				if !strings.HasPrefix(id, "legacy:old:") || db.Commands[5].Lookup("filter", "_id").StringValue() != id {
					t.Fatal(id)
				}
			}
		})
	}
}
