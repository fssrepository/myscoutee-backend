package service

import (
	"context"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/fssrepository/myscoutee-base/server/go/domain/platform/dto"
	platform "github.com/fssrepository/myscoutee-base/server/go/domain/platform/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type paymentGateway struct {
	provider, endpoint, credential, publicURL, merchant string
}

var gatewayHTTP = &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// Demo sessions use the local simulator regardless of the merchant environment.
func gatewayEndpoint(provider string, demo bool) (string, int) {
	if provider != "stripe" && provider != "barion" {
		return "", 400
	}
	if demo {
		prefix := "PAYMENT_" + strings.ToUpper(provider) + "_"
		if !demoSimulator(demo) || !strings.EqualFold(os.Getenv(prefix+"TEST_GATEWAY_ENABLED"), "true") {
			return "", 503
		}
		endpoint := simulatorEndpoint(os.Getenv(prefix + "API_BASE_URL"))
		if endpoint == "" {
			return "", 503
		}
		return endpoint, 200
	}
	if provider == "stripe" {
		return "https://api.stripe.com", 200
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("PAYMENT_BARION_SANDBOX"))) {
	case "", "false":
		return barionAPI, 200
	case "true":
		return barionTestAPI, 200
	default:
		return "", 503
	}
}

func resolveGateway(ctx context.Context, db *mongo.Database, demo bool, provider string, routing bool) (paymentProcessor, int) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	endpoint, status := gatewayEndpoint(provider, demo)
	if status != 200 {
		return nil, status
	}
	g := paymentGateway{provider: provider, endpoint: endpoint}
	if demo {
		cfg, status := gatewayConfiguration(ctx)
		if status != 200 {
			return nil, status
		}
		if !cfg.Connected || !strings.EqualFold(strings.TrimSpace(cfg.Provider), provider) {
			return nil, 503
		}
		g.credential = strings.TrimSpace(cfg.Credential)
		if provider == "stripe" && !strings.HasPrefix(g.credential, "sk_test_") {
			return nil, 503
		}
		g.publicURL = strings.TrimRight(strings.TrimSpace(os.Getenv("PAYMENT_SIMULATOR_APPLICATION_BASE_URL")), "/")
		g.merchant = strings.TrimSpace(os.Getenv("PAYMENT_SIMULATOR_BARION_MERCHANT_ACCOUNT"))
	} else {
		var row struct {
			Payment struct {
				Provider   string               `bson:"providerId"`
				Credential *dto.EncryptedSecret `bson:"credentialEnvelope"`
				PublicURL  string               `bson:"publicBaseUrl"`
				Merchant   string               `bson:"merchantAccount"`
			} `bson:"payment"`
		}
		err := db.Collection("deploymentConfigurations").FindOne(ctx, bson.M{"_id": "deployment-configuration"}, options.FindOne().SetProjection(bson.M{"payment": 1})).Decode(&row)
		if err != nil && err != mongo.ErrNoDocuments {
			return nil, 503
		}
		p := row.Payment
		matches := strings.EqualFold(provider, strings.TrimSpace(p.Provider))
		// New live payments must use the active operator configuration.
		// Historical settlements can still need a previous provider's key.
		if routing && (!matches || p.Credential == nil) {
			return nil, 503
		}
		if matches && p.Credential != nil {
			g.credential, err = (platform.DeploymentSecrets{}).Decrypt("payment-credential/"+provider, *p.Credential)
			if err != nil {
				return nil, 503
			}
		} else {
			g.credential = strings.TrimSpace(os.Getenv("PAYMENT_" + strings.ToUpper(provider) + "_API_KEY"))
		}
		if matches {
			g.publicURL = strings.TrimSpace(p.PublicURL)
			g.merchant = strings.TrimSpace(p.Merchant)
		}
	}
	if g.credential == "" || routing && (g.publicURL == "" || provider == "barion" && g.merchant == "") {
		return nil, 503
	}
	if provider == "stripe" {
		return stripeProcessor{g}, 200
	}
	return barionProcessor{g}, 200
}
