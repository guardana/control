package gatewayconfig

import (
	"os"
	"strings"
	"testing"
)

// TestAMissingRequestIDIsAllowedWhereTheOperatorSaysSo: the key is read from
// the file and from its variable, each on its own.
func TestAMissingRequestIDIsAllowedWhereTheOperatorSaysSo(t *testing.T) {
	const block = "pdp:\n  identifier: https://pdp.example.test\n"
	if pdp := load(t, write(t, block+"  allow_missing_request_id: true\n")).PDP; !pdp.AllowMissingRequestID || pdp.AllowPlaintext {
		t.Errorf("the file's true reads as %t, and allow_plaintext as %t", pdp.AllowMissingRequestID, pdp.AllowPlaintext)
	}
	path := write(t, block)
	setEnv(t, "pdp.allow_missing_request_id", "true")
	if !load(t, path).PDP.AllowMissingRequestID {
		t.Error("the variable's true reads as false")
	}
}

// TestAProxyIsRefusedBesideAMissingRequestID: a proxy may carry two
// questions on one connection, so the two keys together are refused at load,
// naming both and not the proxy's credential; the proxy beside a false reads.
func TestAProxyIsRefusedBesideAMissingRequestID(t *testing.T) {
	const block = "pdp:\n  identifier: http://127.0.0.1:8080\n  allow_plaintext: true\n  proxy: http://operator@127.0.0.1:3128\n"
	_, err := Load(write(t, block+"  allow_missing_request_id: true\n"), os.Environ())
	if err == nil {
		t.Fatal("the loader accepted pdp.proxy beside pdp.allow_missing_request_id: true")
	}
	for _, key := range []string{"pdp.proxy", "pdp.allow_missing_request_id"} {
		if !strings.Contains(err.Error(), key) {
			t.Errorf("the refusal is %q, which does not name %s", err, key)
		}
	}
	if strings.Contains(err.Error(), "operator") {
		t.Errorf("the refusal shows the proxy's credential: %v", err)
	}
	if cfg := load(t, write(t, block+"  allow_missing_request_id: false\n")); cfg.PDP.Proxy == "" {
		t.Error("the proxy beside a false was dropped")
	}
}
