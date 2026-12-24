package client

import (
	"context"
	"fmt"
	"net/http"
)

const mcpServersPath = api3 + "/mcp-servers"

// ListMCPServers returns the names of the MCP servers that are registered
// in the client's workspace. The provider manages none. A workspace keeps
// them, and they count when it is deleted, so the provider asks for them
// before it deletes one. A release without them has no such route: the
// capability table says from which release on a server is asked.
func (c *Client) ListMCPServers(ctx context.Context) ([]string, error) {
	return collect(ctx, func(ctx context.Context, pageToken string) ([]string, string, error) {
		// The token of the last page is null, which reads as none.
		var page struct {
			Servers []struct {
				Name string `json:"name"`
			} `json:"mcp_servers"`
			NextPageToken string `json:"next_page_token"`
		}
		err := c.call(ctx, request{method: http.MethodGet, path: mcpServersPath, query: pageOf(pageToken)}, &page)
		names := make([]string, len(page.Servers))
		for i, server := range page.Servers {
			names[i] = server.Name
		}
		return names, page.NextPageToken, err
	})
}

// RegisterMCPServer registers an MCP server under a name in the client's
// workspace, without a version. It is for the tests, which put into a
// workspace what the provider does not manage: the name is a namespace in
// reverse DNS notation, a slash and a slug, such as com.example/search.
func (c *Client) RegisterMCPServer(ctx context.Context, name string) error {
	r := request{method: http.MethodPost, path: mcpServersPath, body: map[string]string{fieldName: name}}
	// The server answers with the MCP server itself, not inside a key.
	var registered struct {
		Name string `json:"name"`
	}
	if err := c.call(ctx, r, &registered); err != nil {
		return err
	}
	if registered.Name != name {
		return unexpected(r, fmt.Errorf("the answer is no MCP server named %q", name))
	}
	return nil
}
