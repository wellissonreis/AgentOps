package tmux

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func fake(session, all string, calls *int) Runner {
	return func(_ context.Context, args ...string) (string, error) {
		*calls++
		if slices.Contains(args, "-a") {
			return all, nil
		}
		if session == "" {
			return "", errors.New("tmux: can't find session: s")
		}
		return session, nil
	}
}

func TestInspect(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name, session, all, pane, want string
		err                            error
	}{
		{name: "alive", session: "%1|0||/a|b\n", pane: "%1", want: Alive},
		{name: "dead", session: "%1|1|2|/a\n", pane: "%1", want: Dead},
		{name: "closed", session: "%2|0||/a\n", all: "%2\n", pane: "%1", want: Gone},
		{name: "session ended", pane: "%1", want: Gone},
		{name: "foreign pane", session: "%2|0||/a\n", all: "%1\n%2\n", pane: "%1", err: ErrUnauthorized},
	} {
		calls := 0
		s, err := Inspect(ctx, fake(c.session, c.all, &calls), []string{"s"}, "s", c.pane)
		if !errors.Is(err, c.err) || s.Status != c.want {
			t.Errorf("%s: %+v %v", c.name, s, err)
		}
	}
	calls := 0
	if _, err := Inspect(ctx, fake("%1|0||/a", "", &calls), []string{"s"}, "other", "%1"); !errors.Is(err, ErrUnauthorized) || calls != 0 {
		t.Fatal("unauthorized session must not run tmux", err, calls)
	}
	if _, err := Inspect(ctx, fake("", "", &calls), nil, "s", "%1"); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("deny by default", err)
	}
}
