package repository

import (
	"reflect"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestBasketFilterIncludesSucceededOnlyForDisplay(t *testing.T) {
	for _, tc := range []struct{ states, want []string }{
		{ReservationStates, []string{"pending", "active", "failed"}},
		{DisplayStates, []string{"pending", "active", "failed", "succeeded"}},
	} {
		want := bson.M{"sourceId": "event", "status": bson.M{"$in": []string{"draft", "confirmed", "waiting", "approval-pending", "approved", "pay"}}, "$or": bson.A{
			bson.M{"resultState": bson.M{"$exists": false}}, bson.M{"resultState": bson.M{"$in": tc.want}},
		}}
		if got := BasketFilter("event", tc.states); !reflect.DeepEqual(got, want) {
			t.Fatalf("filter %v", got)
		}
	}
}
