package config

import (
	"testing"
	"time"
)

func TestRegistryConfiguration(t *testing.T) {
	for k, v := range map[string]string{"REGISTRY_ENABLED": " True ", "REGISTRY_OUTBOUND_ALLOWED": "false", "REGISTRY_OPERATOR_REGISTRATION_CONFIRMED": "true", "REGISTRY_TRUST_ON_FIRST_USE": "true", "REGISTRY_CONNECT_TIMEOUT": "125", "REGISTRY_REQUEST_TIMEOUT": "2m", "REGISTRY_RETRY_DELAY": "0", "REGISTRY_MAX_RESPONSE_BYTES": "bad", "REGISTRY_BASE_URL": " https://live.test ", "REGISTRY_DEMO_BASE_URL": "https://demo.test", "REGISTRY_DEMO_PRIVATE_KEY_PATH": "demo.pem"} {
		t.Setenv(k, v)
	}
	c := Load(false)
	if !c.Enabled || c.OutboundAllowed || !c.Confirmed || !c.TrustOnFirstUse || c.ConnectTimeout != 125*time.Millisecond || c.RequestTimeout != 2*time.Minute || c.RetryDelay != time.Minute || c.MaxResponseBytes != 1048576 || c.BaseURL != "https://live.test" {
		t.Fatal(c)
	}
	t.Setenv("REGISTRY_MAX_RESPONSE_BYTES", "12")
	t.Setenv("REGISTRY_REQUEST_TIMEOUT", "bad")
	d := Load(true)
	if !d.Demo || !d.OutboundAllowed || d.Confirmed || d.TrustOnFirstUse || d.MaxResponseBytes != 1024 || d.PrivateKey != "demo.pem" || d.BaseURL != "https://demo.test" || d.RequestTimeout != 20*time.Second {
		t.Fatal(d)
	}
}
