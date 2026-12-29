package server

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The MCP SDK's own client finds its way in, from nothing but the address.
func TestConnectWithTheSDK(t *testing.T) {
	a := newApp(t, alice)
	c := a.signedIn(alice)
	h, err := mcpauth.NewAuthorizationCodeHandler(&mcpauth.AuthorizationCodeHandlerConfig{
		ClientIDMetadataDocumentConfig: &mcpauth.ClientIDMetadataDocumentConfig{URL: claudeID},
		RedirectURL:                    claudeBack,
		AuthorizationCodeFetcher: func(_ context.Context, args *mcpauth.AuthorizationArgs) (*mcpauth.AuthorizationResult, error) {
			u, _ := url.Parse(args.URL)
			res, err := c.http.Get(u.String())
			if err != nil {
				return nil, err
			}
			res.Body.Close()
			q := c.decide(res.Header.Get("Location"), true)
			return &mcpauth.AuthorizationResult{Code: q.Get("code"), State: q.Get("state"), Iss: q.Get("iss")}, nil
		},
		Client: http.DefaultClient,
	})
	if err != nil {
		t.Fatal(err)
	}
	ses, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(),
		&mcp.StreamableClientTransport{Endpoint: a.srv.URL + "/mcp", OAuthHandler: h, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ses.Close()
	res, err := ses.CallTool(t.Context(), &mcp.CallToolParams{Name: "add_tasks", Arguments: m{"tasks": []m{{"title": "from Claude"}}}})
	if err != nil || res.IsError {
		t.Fatalf("%v %+v", err, res)
	}
	if !strings.Contains(res.Content[0].(*mcp.TextContent).Text, `"added_by":"Claude"`) {
		t.Fatalf("%+v", res.Content[0])
	}
}
