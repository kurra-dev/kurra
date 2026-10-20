package githubauth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Environment variables a JoinPolicy is parsed from, named in its errors.
const (
	envJoinOrgs    = "KURRA_GITHUB_JOIN_ORGS"
	envJoinDomains = "KURRA_GITHUB_JOIN_EMAIL_DOMAINS"
	envJoinUsers   = "KURRA_GITHUB_JOIN_USERS"
)

// Pagination bounds for the organization-membership listing: GitHub's page
// size ceiling and how many pages are read before giving up (fail closed).
const (
	membershipPageSize = 100
	membershipMaxPages = 5
)

var (
	joinIDPattern     = regexp.MustCompile(`^id:([1-9][0-9]{0,18})$`)
	joinDomainPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
)

// publicMailDomains are domains whose verified mailboxes anyone can obtain;
// allowing one would admit every GitHub account.
var publicMailDomains = map[string]bool{
	"users.noreply.github.com": true, "noreply.github.com": true, "github.com": true,
	"gmail.com": true, "googlemail.com": true, "outlook.com": true, "hotmail.com": true, "live.com": true,
	"yahoo.com": true, "icloud.com": true, "me.com": true, "proton.me": true, "protonmail.com": true,
	"aol.com": true, "gmx.com": true, "mail.com": true,
}

// ghRef names a GitHub user or organization by login or by immutable numeric
// id. Exactly one field is set; the zero value matches nothing.
type ghRef struct{ Login, ID string }

// JoinPolicy says which brand-new GitHub accounts may join the default tenant
// without an invite. The zero value admits nobody.
type JoinPolicy struct {
	Any          bool
	Orgs         []ghRef
	Users        []ghRef
	EmailDomains []string // lower-case ASCII
}

// Configured reports whether the policy can admit anyone.
func (p JoinPolicy) Configured() bool {
	return p.Any || len(p.Orgs) > 0 || len(p.Users) > 0 || len(p.EmailDomains) > 0
}

func (p JoinPolicy) needsOrgs() bool { return len(p.Orgs) > 0 }

// LoginEntries returns the organization and user entries given by login, which
// GitHub lets someone else claim once released; the id: form does not have
// that weakness.
func (p JoinPolicy) LoginEntries() (orgs, users []string) {
	for _, r := range p.Orgs {
		if r.Login != "" {
			orgs = append(orgs, r.Login)
		}
	}
	for _, r := range p.Users {
		if r.Login != "" {
			users = append(users, r.Login)
		}
	}
	return orgs, users
}

// ParseJoinPolicy builds a JoinPolicy from the raw settings. Organization and
// user entries are a GitHub login or id:<number>; domain entries are bare
// lower-case DNS names the operator controls the mailboxes of. Every bad entry
// is reported, naming its setting.
func ParseJoinPolicy(joinAny bool, orgs, domains, users []string) (JoinPolicy, error) {
	p := JoinPolicy{Any: joinAny}
	var errs []error
	for _, raw := range orgs {
		r, err := parseRef(envJoinOrgs, raw)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !slices.Contains(p.Orgs, r) {
			p.Orgs = append(p.Orgs, r)
		}
	}
	for _, raw := range users {
		r, err := parseRef(envJoinUsers, raw)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !slices.Contains(p.Users, r) {
			p.Users = append(p.Users, r)
		}
	}
	for _, raw := range domains {
		d, ok := asciiLower(strings.TrimSpace(raw))
		switch {
		case !ok || !joinDomainPattern.MatchString(d):
			errs = append(errs, fmt.Errorf("%s: %q is not a bare DNS domain such as example.com", envJoinDomains, raw))
		case publicMailDomains[d]:
			errs = append(errs, fmt.Errorf("%s: %q is a public mail domain; list only domains whose every mailbox you control", envJoinDomains, raw))
		case !slices.Contains(p.EmailDomains, d):
			p.EmailDomains = append(p.EmailDomains, d)
		}
	}
	if len(errs) > 0 {
		return JoinPolicy{}, errors.Join(errs...)
	}
	return p, nil
}

func parseRef(setting, raw string) (ghRef, error) {
	v := strings.TrimSpace(raw)
	if lower, ok := asciiLower(v); ok {
		if m := joinIDPattern.FindStringSubmatch(lower); m != nil {
			if _, err := strconv.ParseInt(m[1], 10, 64); err != nil {
				return ghRef{}, fmt.Errorf("%s: %q: id out of range", setting, raw)
			}
			return ghRef{ID: m[1]}, nil
		}
		if githubLoginPattern.MatchString(v) {
			return ghRef{Login: lower}, nil
		}
	}
	return ghRef{}, fmt.Errorf("%s: %q is not a GitHub login or id:<number>", setting, raw)
}

// matches reports whether the account with numeric id and current login is r.
func (r ghRef) matches(id, login string) bool {
	switch {
	case r.ID != "":
		return id == r.ID
	case r.Login != "":
		l, ok := asciiLower(login)
		return ok && l == r.Login
	}
	return false
}

// asciiLower lower-cases ASCII only. ok is false when s has a non-ASCII byte,
// so Unicode case folding can never make two different names equal.
func asciiLower(s string) (string, bool) {
	b := []byte(s)
	for i, c := range b {
		if c >= utf8.RuneSelf {
			return "", false
		}
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b), true
}

// domainAllowed reports whether the domain of email (after its last '@')
// equals one of allowed exactly.
func domainAllowed(allowed []string, email string) bool {
	email = strings.TrimSpace(email)
	at := strings.LastIndexByte(email, '@')
	if at < 1 || at == len(email)-1 {
		return false
	}
	d, ok := asciiLower(email[at+1:])
	return ok && slices.Contains(allowed, d)
}

// joinAllowed reports which rule of the join policy admits acct ("" when none
// does) and the email to provision it with: the matching verified address for
// a domain match, otherwise acct.Email. An error means admission could not be
// decided and nobody is admitted.
func (h *Handler) joinAllowed(ctx context.Context, acct ghAccount) (rule, email string, err error) {
	p := h.Config.Join
	if p.Any {
		if acct.Email == "" {
			return "", "", nil
		}
		return "any", acct.Email, nil
	}
	for _, u := range p.Users {
		if u.matches(acct.Subject, acct.Profile.Login) {
			return "user", acct.Email, nil
		}
	}
	for _, e := range acct.VerifiedEmails {
		if domainAllowed(p.EmailDomains, e) {
			return "email_domain", strings.TrimSpace(e), nil
		}
	}
	if p.needsOrgs() {
		member, err := h.isOrgMember(ctx, acct, p.Orgs)
		if err != nil {
			return "", "", err
		}
		if member {
			return "org", acct.Email, nil
		}
	}
	return "", "", nil
}

// githubMembership is one element of GET /user/memberships/orgs.
type githubMembership struct {
	State        string `json:"state"`
	Role         string `json:"role"`
	Organization struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
	} `json:"organization"`
}

// isOrgMember reports whether acct is an active admin or member (not a
// billing manager, not merely invited) of any of orgs, from the account's own
// organization memberships. A response saying the memberships cannot be read
// (missing scope, an organization restricting OAuth apps or requiring SSO) is
// a deny; any other failure is an error.
func (h *Handler) isOrgMember(ctx context.Context, acct ghAccount, orgs []ghRef) (bool, error) {
	for page := 1; page <= membershipMaxPages; page++ {
		q := url.Values{"state": {"active"}, "per_page": {strconv.Itoa(membershipPageSize)}, "page": {strconv.Itoa(page)}}
		var memberships []githubMembership
		err := h.githubGet(ctx, acct.AccessToken, "https://api.github.com/user/memberships/orgs?"+q.Encode(), &memberships)
		var statusErr *githubStatusError
		if errors.As(err, &statusErr) && (statusErr.Status == 401 || statusErr.Status == 403 || statusErr.Status == 404) {
			slog.WarnContext(ctx, "github join: organization memberships are not readable; check that the OAuth app has the read:org scope and is approved by the organization",
				"status", statusErr.Status, "login", acct.Profile.Login)
			return false, nil
		}
		if err != nil {
			return false, err
		}
		for _, m := range memberships {
			if m.State != "active" || (m.Role != "admin" && m.Role != "member") {
				continue
			}
			id := strconv.FormatInt(m.Organization.ID, 10)
			for _, o := range orgs {
				if o.matches(id, m.Organization.Login) {
					return true, nil
				}
			}
		}
		if len(memberships) < membershipPageSize {
			return false, nil
		}
	}
	return false, fmt.Errorf("github organization memberships exceed %d entries", membershipMaxPages*membershipPageSize)
}

// pendingInvite reports whether a live invite is bound to this exact GitHub
// account (login and numeric id). A store failure is an error, not "no invite".
func (h *Handler) pendingInvite(ctx context.Context, acct ghAccount) (bool, error) {
	if acct.Profile.Login == "" || acct.Subject == "" {
		return false, nil
	}
	invites, err := h.invitesFor(ctx, acct.Profile.Login, acct.Subject)
	if err != nil {
		return false, err
	}
	return len(invites) > 0, nil
}
