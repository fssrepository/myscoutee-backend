package util

import (
	"math"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestGreatCircleDistanceRequiresFourFiniteCoordinates(t *testing.T) {
	point := func(lat, lon any) bson.M {
		return bson.M{"locationCoordinates": bson.M{"latitude": lat, "longitude": lon}}
	}
	origin := point(int32(0), int64(0))
	for _, tc := range []struct{ a, b bson.M }{{nil, origin}, {point(0, nil), origin}, {origin, point(math.NaN(), 0)}, {origin, point(0, math.Inf(-1))}} {
		if n, ok := HaversineMeters(tc.a, tc.b); ok || n != 0 {
			t.Fatal(n, ok)
		}
	}
	if n, ok := HaversineMeters(origin, point(0, 180.0)); !ok || math.Abs(n-math.Pi*6371000) > 0.001 {
		t.Fatal(n, ok)
	}
}
func TestTopicNormalization(t *testing.T) {
	if got := NormalizeTopic("  ## ÁRVi\u0301z  "); got != "arviz" {
		t.Fatal(got)
	}
}
