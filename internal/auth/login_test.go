package auth

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/bluesky-social/indigo/atproto/atcrypto"
)

func TestClientMetadata(t *testing.T) {
	key, err := atcrypto.GeneratePrivateKeyP256()
	if err != nil {
		t.Fatal(err)
	}
	allowed, _ := ParseAllowlist("*")
	l, err := NewLogin(LoginConfig{PublicURL: "https://todo.example.com", Allowed: allowed, SpaceScope: "space:com.example.list", Key: key})
	if err != nil {
		t.Fatal(err)
	}
	var md struct {
		Scope  string
		Method string `json:"token_endpoint_auth_method"`
		JWKS   struct{ Keys []map[string]any }
	}
	if err := json.Unmarshal(l.ClientMetadata(), &md); err != nil {
		t.Fatal(err)
	}
	if md.Scope != "atproto space:com.example.list" || md.Method != "private_key_jwt" || len(md.JWKS.Keys) != 1 {
		t.Fatalf("%s", l.ClientMetadata())
	}
	if _, private := md.JWKS.Keys[0]["d"]; private || strings.Contains(string(l.ClientMetadata()), key.Multibase()) {
		t.Fatal("the private key is public")
	}
}

func TestParseAllowlist(t *testing.T) {
	for _, in := range []string{"", " , ", "alice.bsky.social", "did:key:z6Mk"} {
		if _, err := ParseAllowlist(in); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}
