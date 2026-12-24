package client

import (
	"context"
	"fmt"
	"net/http"
)

const skillsPath = api3 + "/skills"

// Skill is a skill of the registry, of which the provider reads what
// identifies it: its name, and the organization it belongs to, which is
// empty for a skill of none.
type Skill struct {
	Name         string `json:"name"`
	Organization string `json:"organization"`
}

// ListSkills returns the skills that are registered in the client's
// workspace. The provider manages none. A workspace keeps them, and they
// count when it is deleted, so the provider asks for them before it deletes
// one. A release without them has no such route: the capability table says
// from which release on a server is asked.
func (c *Client) ListSkills(ctx context.Context) ([]Skill, error) {
	return collect(ctx, func(ctx context.Context, pageToken string) ([]Skill, string, error) {
		// The token of the last page is null, which reads as none.
		var page struct {
			Skills        []Skill `json:"skills"`
			NextPageToken string  `json:"next_page_token"`
		}
		err := c.call(ctx, request{method: http.MethodGet, path: skillsPath, query: pageOf(pageToken)}, &page)
		return page.Skills, page.NextPageToken, err
	})
}

// RegisterSkill registers a skill under a name in the client's workspace,
// without an organization and without a version. It is for the tests, which
// put into a workspace what the provider does not manage.
func (c *Client) RegisterSkill(ctx context.Context, name string) error {
	r := request{method: http.MethodPost, path: skillsPath, body: map[string]string{fieldName: name}}
	// The server answers with the skill itself, not inside a key.
	var registered Skill
	if err := c.call(ctx, r, &registered); err != nil {
		return err
	}
	if registered.Name != name {
		return unexpected(r, fmt.Errorf("the answer is no skill named %q", name))
	}
	return nil
}
