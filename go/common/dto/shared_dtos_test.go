package dto

import (
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestDocumentUsesNestedMapsForTypedRequests(t *testing.T) {
	v, err := Document(SubEventItem{Pricing: &PricingConfig{BasePrice: new(12.5)}})
	if err != nil || v["pricing"].(bson.M)["basePrice"] != 12.5 {
		t.Fatal(v, err)
	}
	if v, err = Document(bson.M{"unsupported": make(chan bool)}); v != nil || err == nil {
		t.Fatal(v, err)
	}
}
