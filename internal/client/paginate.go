package client

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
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

// pageOf is the query of a list that is read in pages of the size every
// paged list of the tested releases takes.
func pageOf(pageToken string) url.Values {
	query := url.Values{fieldMaxResults: {strconv.Itoa(searchPageSize)}}
	if pageToken != "" {
		query.Set(fieldPageToken, pageToken)
	}
	return query
}
