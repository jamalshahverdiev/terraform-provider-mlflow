package client

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestCollect(t *testing.T) {
	t.Parallel()
	type page struct {
		items []int
		next  string
		err   error
	}
	boom := errors.New("boom")
	tests := []struct {
		name       string
		pages      map[string]page // by the token that asks for them
		want       []int
		wantTokens []string
		wantErr    string
	}{
		{
			name:       "one page",
			pages:      map[string]page{"": {items: []int{1, 2}}},
			want:       []int{1, 2},
			wantTokens: []string{""},
		},
		{
			name: "three pages",
			pages: map[string]page{
				"":   {items: []int{1, 2}, next: "t1"},
				"t1": {items: []int{3}, next: "t2"},
				"t2": {items: []int{4, 5}},
			},
			want:       []int{1, 2, 3, 4, 5},
			wantTokens: []string{"", "t1", "t2"},
		},
		{
			name:       "nothing at all",
			pages:      map[string]page{"": {}},
			wantTokens: []string{""},
		},
		{
			name: "an empty page in the middle",
			pages: map[string]page{
				"":   {next: "t1"},
				"t1": {items: []int{9}},
			},
			want:       []int{9},
			wantTokens: []string{"", "t1"},
		},
		{
			name: "a token comes back",
			pages: map[string]page{
				"":   {items: []int{1}, next: "t1"},
				"t1": {items: []int{2}, next: "t2"},
				"t2": {items: []int{3}, next: "t1"},
			},
			wantTokens: []string{"", "t1", "t2"},
			wantErr:    `the server returned the page token "t1" twice; stopped after 3 items`,
		},
		{
			name:       "a page points at itself",
			pages:      map[string]page{"": {items: []int{1}, next: "same"}, "same": {items: []int{1}, next: "same"}},
			wantTokens: []string{"", "same"},
			wantErr:    `the server returned the page token "same" twice; stopped after 2 items`,
		},
		{
			name: "a page fails",
			pages: map[string]page{
				"":   {items: []int{1}, next: "t1"},
				"t1": {err: boom},
			},
			wantTokens: []string{"", "t1"},
			wantErr:    "boom",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var tokens []string
			got, err := collect(t.Context(), func(_ context.Context, token string) ([]int, string, error) {
				tokens = append(tokens, token)
				if len(tokens) > 10 {
					t.Fatal("collect does not stop")
				}
				answer := tc.pages[token]
				return answer.items, answer.next, answer.err
			})
			if fmt.Sprint(tokens) != fmt.Sprint(tc.wantTokens) {
				t.Errorf("tokens asked = %q, want %q", tokens, tc.wantTokens)
			}
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("collect() error = %v, want %q", err, tc.wantErr)
				}
				if got != nil {
					t.Errorf("collect() returned %v next to an error; half a list must not be used", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("collect() = %v", err)
			}
			if fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Errorf("collect() = %v, want %v", got, tc.want)
			}
		})
	}
}
