package notify

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/nicholas-fedor/shoutrrr"
	"github.com/nicholas-fedor/shoutrrr/pkg/types"
)

// The shoutrrr channel reaches services Mindon has no form for (Pushover,
// Matrix, Teams, Signal, …), each written as one URL.

// skipServices are schemes that would do nothing useful here.
var skipServices = []string{"logger"}

const teamsPrefix = "teams://?host="

// serviceURL accepts a Teams workflow address pasted as it is: shoutrrr wants
// it percent-encoded, which nobody does by hand.
func serviceURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if rest, ok := strings.CutPrefix(raw, teamsPrefix); ok && strings.HasPrefix(rest, "https://") {
		return teamsPrefix + url.QueryEscape(rest)
	}
	return raw
}

func validateServiceURL(raw string) error {
	raw = serviceURL(raw)
	scheme, _, ok := strings.Cut(raw, "://")
	if !ok || scheme == "" {
		return errors.New("service URL must look like pushover://… or matrix://…")
	}
	if slices.Contains(skipServices, strings.ToLower(scheme)) {
		return fmt.Errorf("%q is not a notification service", scheme)
	}
	if _, err := shoutrrr.CreateSender(raw); err != nil {
		return fmt.Errorf("service URL: %s", redactService(err.Error(), raw))
	}
	return nil
}

func sendService(ctx context.Context, c Config, m Message) error {
	raw := serviceURL(c.URL)
	title := m.emoji() + " " + m.Title
	// The title travels in the text: not every service has a title field,
	// and one that doesn't would drop it.
	err := shoutrrr.SendContext(ctx, raw, title+"\n"+m.text(), &types.Params{})
	if err != nil {
		return errors.New(redactService(err.Error(), raw))
	}
	return nil
}

var urlInText = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*)://[^\s"']+`)

// redactService takes the service's URL and its parts (tokens, passwords,
// ids) out of an error before it is logged or shown.
func redactService(msg, raw string) string {
	msg = urlInText.ReplaceAllString(msg, "$1://••••••")
	var parts []string
	if u, err := url.Parse(raw); err == nil {
		if u.User != nil {
			p, _ := u.User.Password()
			parts = append(parts, u.User.Username(), p)
		}
		parts = append(parts, u.Host, u.Hostname())
		parts = append(parts, strings.Split(u.Path, "/")...)
		for _, vs := range u.Query() {
			parts = append(parts, vs...)
		}
	}
	slices.SortFunc(parts, func(a, b string) int { return len(b) - len(a) })
	for _, p := range parts {
		if len(p) >= 6 {
			msg = strings.ReplaceAll(msg, p, "••••••")
			msg = strings.ReplaceAll(msg, url.QueryEscape(p), "••••••")
		}
	}
	return msg
}
