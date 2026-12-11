package client

import (
	"context"
	"fmt"
)

// collect reads every page of a list. fetch gets the token of the page to
// read, empty for the first, and returns the items and the token of the
// next page, empty after the last. A token that comes back a second time
// would loop for ever, so it ends the list with an error.
func collect[T any](
	ctx context.Context,
	fetch func(ctx context.Context, pageToken string) ([]T, string, error),
) ([]T, error) {
	var all []T
	seen := map[string]bool{}
	for token := ""; ; {
		items, next, err := fetch(ctx, token)
		if err != nil {
			return nil, err
		}
		all = append(all, items...)
		if next == "" {
			return all, nil
		}
		if seen[next] {
			return nil, fmt.Errorf("the server returned the page token %q twice; stopped after %d items", next, len(all))
		}
		seen[next] = true
		token = next
	}
}
