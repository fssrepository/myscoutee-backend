package service

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/registry"
	p "github.com/fssrepository/myscoutee-registry/registry/protocol"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func updatePresencePayload(d bson.M) {
	q, err := presenceRequest(d)
	if err != nil {
		panic(err)
	}
	d["payloadHash"] = p.Digest(p.GlobalIdentityPresenceBatchPayload(q))
}

func presenceChunk(src bson.M, ids []string) bson.M {
	if ids == nil {
		ids = []string{}
	}
	d := bson.M{"_id": bson.NewObjectID(), "version": int64(0), "schemaVersion": 2, "registryScope": "example", "deploymentId": "deploy", "qmauReportId": src["_id"].(bson.ObjectID).Hex(), "qmauCommitmentHash": src["commitmentHash"], "period": src["period"], "revision": src["revision"], "reportedQmauCount": src["qualifiedMauCount"], "keyVersion": int64(1), "suite": p.GlobalIdentityVOPRFSuite, "submissionId": "gipsub_" + strings.Repeat("a", 32), "chunkIndex": int32(0), "chunkCount": int32(1), "totalCommitmentCount": int64(len(ids)), "commitmentSetHash": presenceSetHash(ids), "networkIdentityCommitments": ids, "materializationComplete": true, "idempotencyKey": "gipresencechunk_test", "status": "PENDING", "attemptCount": int32(0)}
	updatePresencePayload(d)
	return d
}
func markAttempt(d bson.M) {
	d["attemptCount"] = int32(1)
	d["lastAttempt"] = bson.M{"timestamp": identityAt, "nonce": "attempt_1", "signature": "value"}
}
func acceptedPresence(d bson.M, complete bool) {
	markAttempt(d)
	d["status"] = "ACCEPTED"
	d["acceptedAt"] = identityAt
	d["acceptedResponse"] = storeIdentityPresenceBatchResponse(p.GlobalIdentityPresenceBatchResponse{BatchID: operatorBatchID(), AcceptedAt: identityAt, Complete: complete})
}

func TestPresenceRequestHistory(t *testing.T) {
	q := p.GlobalIdentityPresenceBatchRequest{}
	hash := presenceRequestHash(q, identityAt, "attempt_1")
	maxed := make([]string, maxPresenceAttempts)
	for i := range maxed {
		maxed[i] = p.Digest([]byte(strconv.Itoa(i)))
	}
	for _, d := range []bson.M{
		{"signedRequestHashes": bson.A{1}}, {"signedRequestHashes": make([]string, maxPresenceAttempts+1)},
		{"signedRequestHashes": []string{"bad"}}, {"signedRequestHashes": []string{hash, hash}},
		{}, {"attemptCount": 1}, {"attemptCount": 0, "signedRequestHashes": []string{hash}},
		{"attemptCount": 1, "lastAttempt": bson.M{}}, {"attemptCount": 1, "lastAttempt": bson.M{"timestamp": identityAt}}, {"attemptCount": 1, "lastAttempt": bson.M{"timestamp": identityAt, "nonce": "attempt_1"}},
		{"attemptCount": maxPresenceAttempts, "signedRequestHashes": maxed, "lastAttempt": bson.M{"timestamp": identityAt, "nonce": "attempt_1", "signature": "signed"}},
	} {
		if _, err := presenceHashes(d, q); err != registry.ErrState {
			t.Fatal(err)
		}
	}
	d := bson.M{}
	markAttempt(d)
	for _, v := range []any{nil, bson.A{hash}, []string{hash}} {
		d["signedRequestHashes"] = v
		if got, err := presenceHashes(d, q); err != nil || !slices.Equal(got, []string{hash}) {
			t.Fatal(got, err)
		}
	}
}
func TestPresenceMetadata(t *testing.T) {
	n := newIdentityNetwork()
	src := monthReport(identityMonth)
	ids := []string{p.Digest([]byte("a")), p.Digest([]byte("b"))}
	slices.Sort(ids)
	d := presenceChunk(src, ids[:1])
	if _, err := validatePresence(n, d, bson.M{}); err != registry.ErrState {
		t.Fatal(err)
	}
	for _, change := range []bson.M{
		{"networkIdentityCommitments": nil}, {"schemaVersion": 1}, {"qmauReportId": "bad"}, {"qmauCommitmentHash": "bad"}, {"period": "bad"}, {"revision": 2}, {"reportedQmauCount": 3}, {"registryScope": "other"}, {"deploymentId": "other"},
		{"suite": "other"}, {"keyVersion": 0}, {"submissionId": "bad"}, {"chunkIndex": -1}, {"chunkCount": 0}, {"chunkCount": maxPresenceChunks + 1}, {"totalCommitmentCount": 0}, {"totalCommitmentCount": 2}, {"commitmentSetHash": "bad"}, {"idempotencyKey": "bad"}, {"supersedesBatchId": "bad"}, {"networkIdentityCommitments": []string{"bad"}}, {"attemptCount": -1}, {"payloadHash": "bad"},
		{"acceptedResponse": bson.M{}}, {"acceptedAt": identityAt}, {"status": "other"},
	} {
		row := maps.Clone(d)
		maps.Copy(row, change)
		if _, err := validatePresence(n, row, src); err != registry.ErrState {
			t.Fatal(change, err)
		}
	}
	for _, values := range [][]string{{ids[1], ids[0]}, make([]string, 4097), make([]string, presenceSize+1)} {
		source := maps.Clone(src)
		source["qualifiedMauCount"] = len(values)
		if _, err := validatePresence(n, presenceChunk(source, values), source); err != registry.ErrState {
			t.Fatal(len(values), err)
		}
	}
	for _, change := range []bson.M{
		{"status": "PENDING"}, {"attemptCount": 1, "lastAttempt": bson.M{"timestamp": identityAt, "nonce": "attempt_1", "signature": "sig"}}, {"nextRetryAt": identityAt}, {"lastFailure": bson.M{"retryable": true}}, {"lastFailure": bson.M{"retryable": false, "code": "bad"}},
	} {
		row := maps.Clone(d)
		blockPresence(row, presenceMismatch, identityAt)
		maps.Copy(row, change)
		if _, err := validatePresence(n, row, src); err != registry.ErrState {
			t.Fatal(change, err)
		}
	}
	for _, key := range []string{"duplicate", "complete", "acceptedAt"} {
		row := maps.Clone(d)
		acceptedPresence(row, true)
		delete(nested(row, "acceptedResponse"), key)
		if _, err := validatePresence(n, row, src); err != registry.ErrState {
			t.Fatal(key, err)
		}
	}
}

func TestPresenceRevisionStructure(t *testing.T) {
	n := newIdentityNetwork()
	src := monthReport(identityMonth)
	src["qualifiedMauCount"] = 3
	ids := []string{p.Digest([]byte("a")), p.Digest([]byte("b"))}
	slices.Sort(ids)
	pair := func() []bson.M {
		rows := []bson.M{presenceChunk(src, ids[:1]), presenceChunk(src, ids[1:])}
		for i, d := range rows {
			d["chunkIndex"] = i
			d["chunkCount"] = 2
			d["totalCommitmentCount"] = 2
			d["commitmentSetHash"] = presenceSetHash(ids)
			updatePresencePayload(d)
		}
		return rows
	}
	for key, value := range (bson.M{"chunkIndex": 0, "submissionId": "gipsub_" + strings.Repeat("b", 32), "keyVersion": 2, "commitmentSetHash": p.Digest([]byte("other")), "chunkCount": 3, "totalCommitmentCount": 3, "supersedesBatchId": operatorBatchID()}) {
		rows := pair()
		rows[1][key] = value
		updatePresencePayload(rows[1])
		if v, err := inspectPresence(n, rows, src); err != nil || v.ready {
			t.Fatal(key, v, err)
		}
	}
	for _, tc := range []string{"empty", "invalid", "accepted after pending", "early final", "partial", "count", "order", "hash", "final", "superseded"} {
		rows := pair()
		switch tc {
		case "empty":
			rows = nil
		case "invalid":
			rows[0]["version"] = 3
			delete(rows[0], "payloadHash")
		case "accepted after pending":
			acceptedPresence(rows[1], true)
		case "early final":
			acceptedPresence(rows[0], true)
		case "partial":
			rows = rows[:1]
			acceptedPresence(rows[0], true)
		case "count":
			for _, d := range rows {
				d["totalCommitmentCount"] = 3
				updatePresencePayload(d)
			}
		case "order":
			for i, d := range rows {
				d["networkIdentityCommitments"] = []string{ids[1-i]}
				updatePresencePayload(d)
			}
		case "hash":
			for _, d := range rows {
				d["commitmentSetHash"] = presenceSetHash(nil)
				updatePresencePayload(d)
			}
		case "final":
			acceptedPresence(rows[0], false)
			acceptedPresence(rows[1], true)
		case "superseded":
			blockPresence(rows[0], presenceSuperseded, identityAt)
		}
		v, err := inspectPresence(n, rows, src)
		if tc == "final" {
			if err != nil || !v.final || !v.ready || !v.started || v.batch != operatorBatchID() {
				t.Fatal(v, err)
			}
		} else if tc == "superseded" {
			if err != nil || v.ready || v.skippable {
				t.Fatal(v, err)
			}
		} else if err != registry.ErrState {
			t.Fatal(tc, v, err)
		}
	}
}
