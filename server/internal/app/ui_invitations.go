package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

const (
	invitationStatusGone       = 410
	invitationCodeLen          = 16
	invitationAlphabet         = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	invitationNameMax          = 100
	invitationLoginBaseMax     = 56
	invitationPersonalCodeMin  = 8
	invitationSessionTTLPublic = 7 * 24 * time.Hour
	invitationSessionTTLLocal  = 30 * 24 * time.Hour
)

var (
	invitationEmailRegex = regexp.MustCompile(`^[^@\s]+@[^@\s.]+(?:\.[^@\s.]+)+$`)
	invitationLoginRegex = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)
	invitationNonAlnumRe = regexp.MustCompile(`[^a-z0-9]+`)
	invitationNameSplit  = regexp.MustCompile(`[._+\-\s]+`)
)

// UIInvitationPreviewResult holds the organization, role, and optional prefill values for an invitation preview.
type UIInvitationPreviewResult struct {
	OrganizationName string
	Role             string
	Email            *string
	DisplayName      *string
}

// UIAcceptInvitationInput carries the validated request fields for accepting an invitation.
type UIAcceptInvitationInput struct {
	Code          string
	AsCurrentUser bool
	CurrentUserID int64
	Login         *string
	DisplayName   *string
	Email         *string
	PersonalCode  *string
	IsHTTPS       bool
	ClientIP      string
	UserAgent     string
}

// UIAcceptInvitationResult holds the accepted user, organization, and optional session cookie details.
type UIAcceptInvitationResult struct {
	UserID            int64
	Login             string
	DisplayName       string
	Email             string
	NewUser           bool
	OrganizationID    int64
	OrganizationName  string
	Role              string
	RawSessionToken   string
	SessionExpiresAt  time.Time
	SessionTTLSeconds int
}

// PreviewInvitation validates an invitation code and returns organization details and a proposed display name.
func (s *UIService) PreviewInvitation(ctx context.Context, code string) (UIInvitationPreviewResult, error) {
	now := s.clock.Now().UTC()
	normCode, ok := normalizeInvitationCode(code)
	if !ok {
		return UIInvitationPreviewResult{}, checkInvitationUsable(false, nil, nil, time.Time{}, now)
	}
	row, err := s.repo.GetInvitationPreviewByHash(ctx, SHA256Hex(normCode))
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return UIInvitationPreviewResult{}, checkInvitationUsable(false, nil, nil, time.Time{}, now)
		}
		return UIInvitationPreviewResult{}, err
	}
	if err := checkInvitationUsable(true, row.RevokedAt, row.UsedAt, row.ExpiresAt, now); err != nil {
		return UIInvitationPreviewResult{}, err
	}
	if err := checkInvitationOrgActive(row.OrganizationState); err != nil {
		return UIInvitationPreviewResult{}, err
	}

	var validEmail *string
	var proposedName *string
	if row.Email != nil {
		if e, eErr := normalizeAndValidateInvitationEmail(*row.Email); eErr == nil {
			validEmail = &e
			takenNames, _ := s.repo.ListUserDisplayNames(ctx)
			dn := freeDisplayName(proposedNameFromEmail(e), takenNames)
			proposedName = &dn
		}
	}
	return UIInvitationPreviewResult{
		OrganizationName: row.OrganizationName,
		Role:             row.Role,
		Email:            validEmail,
		DisplayName:      proposedName,
	}, nil
}

// AcceptInvitation validates and accepts an organization invitation for a new or existing user.
func (s *UIService) AcceptInvitation(ctx context.Context, in UIAcceptInvitationInput) (UIAcceptInvitationResult, error) {
	now := s.clock.Now().UTC()
	normCode, ok := normalizeInvitationCode(in.Code)
	if !ok {
		return UIAcceptInvitationResult{}, checkInvitationUsable(false, nil, nil, time.Time{}, now)
	}
	codeHash := SHA256Hex(normCode)
	if in.AsCurrentUser && in.CurrentUserID <= 0 {
		return UIAcceptInvitationResult{}, domain.Unauthorized(
			apiv3.CodeInterfaceLocked,
			"No open session: joining with your account requires being signed in.",
			"Sign in, or create a new account with the invitation.",
		)
	}

	var (
		requestedLogin string
		requestedName  string
		codeFactorHash []byte
		rawToken       string
		sessionParams  *ports.InvitationSessionParams
		sessionTTL     int
	)
	if !in.AsCurrentUser {
		var err error
		requestedLogin, requestedName, codeFactorHash, err = s.prepareNewInvitationUser(ctx, codeHash, now, in)
		if err != nil {
			return UIAcceptInvitationResult{}, err
		}
		rawToken, sessionParams, sessionTTL, err = buildInvitationSession(now, in.IsHTTPS, in.ClientIP, in.UserAgent)
		if err != nil {
			return UIAcceptInvitationResult{}, err
		}
	}

	txParams := ports.AcceptInvitationTxParams{
		CodeHash:      codeHash,
		Now:           now,
		AsCurrentUser: in.AsCurrentUser,
		CurrentUserID: in.CurrentUserID,
		Session:       sessionParams,
	}
	checkUsable := func(inv ports.LockedInvitationRow) error {
		if err := checkInvitationUsable(true, inv.RevokedAt, inv.UsedAt, inv.ExpiresAt, now); err != nil {
			return err
		}
		return checkInvitationOrgActive(inv.OrganizationState)
	}
	resolveNewUser := func(
		inv ports.LockedInvitationRow,
		checkEmailTaken func(string) (bool, error),
		loadExisting func() ([]ports.ExistingUserIdentity, error),
	) (ports.ResolvedInvitationNewUser, error) {
		return resolveNewInvitationUser(inv, in.Email, requestedLogin, requestedName, codeFactorHash, checkEmailTaken, loadExisting)
	}

	txRes, err := s.repo.AcceptInvitationTx(ctx, txParams, checkUsable, resolveNewUser)
	if err != nil {
		return UIAcceptInvitationResult{}, mapAcceptInvitationError(err, txRes.OrganizationName, now)
	}

	out := UIAcceptInvitationResult{
		UserID:           txRes.UserID,
		Login:            txRes.Login,
		DisplayName:      txRes.DisplayName,
		Email:            txRes.Email,
		NewUser:          txRes.NewUser,
		OrganizationID:   txRes.OrganizationID,
		OrganizationName: txRes.OrganizationName,
		Role:             txRes.Role,
	}
	if sessionParams != nil {
		out.RawSessionToken = rawToken
		out.SessionExpiresAt = sessionParams.ExpiresAt
		out.SessionTTLSeconds = sessionTTL
	}
	return out, nil
}

func (s *UIService) prepareNewInvitationUser(ctx context.Context, codeHash string, now time.Time, in UIAcceptInvitationInput) (string, string, []byte, error) {
	var requestedLogin, requestedName string
	if in.Login != nil && strings.TrimSpace(*in.Login) != "" {
		requestedLogin = strings.ToLower(strings.TrimSpace(*in.Login))
		if !invitationLoginRegex.MatchString(requestedLogin) {
			return "", "", nil, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"The login must be 2 to 63 characters: lowercase letters, digits, and hyphens.",
				"Choose another login.",
				apiv3.FieldProblem{Name: "login", Problem: "format"},
			)
		}
	}
	if in.DisplayName != nil && strings.TrimSpace(*in.DisplayName) != "" {
		dn, err := validateInvitationShortName(*in.DisplayName, "display_name")
		if err != nil {
			return "", "", nil, err
		}
		requestedName = dn
	}

	status, err := s.repo.GetInvitationStatusByHash(ctx, codeHash)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return "", "", nil, checkInvitationUsable(false, nil, nil, time.Time{}, now)
		}
		return "", "", nil, err
	}
	if err := checkInvitationUsable(true, status.RevokedAt, status.UsedAt, status.ExpiresAt, now); err != nil {
		return "", "", nil, err
	}
	if err := checkInvitationOrgActive(status.OrganizationState); err != nil {
		return "", "", nil, err
	}
	if in.PersonalCode == nil || len([]rune(strings.TrimSpace(*in.PersonalCode))) < invitationPersonalCodeMin {
		return "", "", nil, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"The personal code must be at least 8 characters.",
			"Choose a personal code of at least 8 characters.",
			apiv3.FieldProblem{Name: "personal_code", Problem: "format"},
		)
	}
	codeFactorHash, err := HashPersonalCode(*in.PersonalCode)
	if err != nil {
		return "", "", nil, fmt.Errorf("hash personal code: %w", err)
	}
	return requestedLogin, requestedName, codeFactorHash, nil
}

func resolveNewInvitationUser(
	inv ports.LockedInvitationRow,
	inputEmail *string,
	requestedLogin string,
	requestedName string,
	codeFactorHash []byte,
	checkEmailTaken func(string) (bool, error),
	loadExisting func() ([]ports.ExistingUserIdentity, error),
) (ports.ResolvedInvitationNewUser, error) {
	resolvedEmail, err := resolveInvitationEmail(inv.Email, inputEmail)
	if err != nil {
		return ports.ResolvedInvitationNewUser{}, err
	}
	if resolvedEmail != "" {
		taken, err := checkEmailTaken(resolvedEmail)
		if err != nil {
			return ports.ResolvedInvitationNewUser{}, err
		}
		if taken {
			return ports.ResolvedInvitationNewUser{}, domain.Conflict(
				apiv3.CodeAddressTaken,
				fmt.Sprintf("Address %s already belongs to another account.", resolvedEmail),
				"Sign in with your existing account to join the organization.",
			)
		}
	}

	existing, err := loadExisting()
	if err != nil {
		return ports.ResolvedInvitationNewUser{}, err
	}
	allLogins := make([]string, 0, len(existing))
	allNames := make([]string, 0, len(existing))
	allEmails := make(map[string]struct{}, len(existing))
	for _, u := range existing {
		allLogins = append(allLogins, u.Login)
		allNames = append(allNames, u.DisplayName)
		allEmails[strings.ToLower(u.Email)] = struct{}{}
	}

	userLogin, err := resolveInvitationLogin(requestedLogin, resolvedEmail, requestedName, allLogins)
	if err != nil {
		return ports.ResolvedInvitationNewUser{}, err
	}
	userName, err := resolveInvitationDisplayName(requestedName, resolvedEmail, requestedLogin, allNames)
	if err != nil {
		return ports.ResolvedInvitationNewUser{}, err
	}
	userEmail := resolvedEmail
	if userEmail == "" {
		userEmail = pickFallbackEmail(userLogin, allEmails)
	}
	return ports.ResolvedInvitationNewUser{
		Login:          userLogin,
		DisplayName:    userName,
		Email:          userEmail,
		CodeFactorHash: codeFactorHash,
	}, nil
}

func resolveInvitationEmail(invEmail, inputEmail *string) (string, error) {
	if invEmail != nil && strings.TrimSpace(*invEmail) != "" {
		email, err := normalizeAndValidateInvitationEmail(*invEmail)
		if err != nil {
			return "", domain.Conflict(
				apiv3.RefusalCode("invitation_without_address"),
				"This invitation carries an invalid e-mail address.",
				"Ask for a new invitation sent to your e-mail address.",
			)
		}
		return email, nil
	}
	if inputEmail != nil && strings.TrimSpace(*inputEmail) != "" {
		return normalizeAndValidateInvitationEmail(*inputEmail)
	}
	return "", nil
}

func resolveInvitationLogin(requestedLogin, resolvedEmail, requestedName string, allLogins []string) (string, error) {
	if requestedLogin != "" {
		for _, lg := range allLogins {
			if strings.EqualFold(lg, requestedLogin) {
				return "", domain.Conflict(
					apiv3.CodeIdentifierTaken,
					fmt.Sprintf("Login %q is already taken.", requestedLogin),
					"Choose another login.",
				)
			}
		}
		return requestedLogin, nil
	}
	switch {
	case resolvedEmail != "":
		return loginFromEmail(resolvedEmail, allLogins), nil
	case requestedName != "":
		return loginFromEmail(requestedName+"@local", allLogins), nil
	default:
		return loginFromEmail("member@local", allLogins), nil
	}
}

func resolveInvitationDisplayName(requestedName, resolvedEmail, requestedLogin string, allNames []string) (string, error) {
	if requestedName != "" {
		reqKey := displayNameKey(requestedName)
		for _, dn := range allNames {
			if displayNameKey(dn) == reqKey {
				return "", domain.Conflict(
					apiv3.CodeDisplayNameTaken,
					fmt.Sprintf("The display name %q is already taken.", requestedName),
					"Choose another display name.",
				)
			}
		}
		return requestedName, nil
	}
	switch {
	case resolvedEmail != "":
		return freeDisplayName(proposedNameFromEmail(resolvedEmail), allNames), nil
	case requestedLogin != "":
		return freeDisplayName(requestedLogin, allNames), nil
	default:
		return freeDisplayName("Member", allNames), nil
	}
}

func pickFallbackEmail(userLogin string, allEmails map[string]struct{}) string {
	candidate := userLogin + "@agora.local"
	for n := 2; ; n++ {
		if _, exists := allEmails[candidate]; !exists {
			return candidate
		}
		candidate = fmt.Sprintf("%s-%d@agora.local", userLogin, n)
	}
}

func buildInvitationSession(now time.Time, isHTTPS bool, rawIP, rawUA string) (string, *ports.InvitationSessionParams, int, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", nil, 0, fmt.Errorf("generate session token: %w", err)
	}
	rawToken := hex.EncodeToString(buf)
	ttl := invitationSessionTTLLocal
	origin := "lan"
	if isHTTPS {
		ttl = invitationSessionTTLPublic
		origin = "public"
	}
	ip := rawIP
	if ip == "" {
		ip = "127.0.0.1"
	}
	ip = domain.TruncateRunes(ip, 64)
	ua := domain.TruncateRunes(strings.TrimSpace(rawUA), 200)
	return rawToken, &ports.InvitationSessionParams{
		TokenHash: SHA256Hex(rawToken),
		ExpiresAt: now.Add(ttl),
		ClientIP:  ip,
		Origin:    origin,
		Browser:   ua,
	}, int(ttl.Seconds()), nil
}

func mapAcceptInvitationError(err error, orgName string, now time.Time) error {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return checkInvitationUsable(false, nil, nil, time.Time{}, now)
	case errors.Is(err, ports.ErrAlreadyOrganizationMember):
		return domain.Conflict(
			apiv3.CodeAlreadyMember,
			fmt.Sprintf("You are already a member of %q.", orgName),
			"Nothing to do: the invitation remains available.",
		)
	case errors.Is(err, ports.ErrInvitationAlreadyUsed):
		return checkInvitationUsable(true, nil, &now, now, now)
	default:
		return err
	}
}

func normalizeInvitationCode(typed string) (string, bool) {
	var b strings.Builder
	for _, r := range strings.ToUpper(typed) {
		if unicode.IsSpace(r) || r == '-' {
			continue
		}
		switch r {
		case 'O':
			r = '0'
		case 'I', 'L':
			r = '1'
		}
		if !strings.ContainsRune(invitationAlphabet, r) {
			return "", false
		}
		b.WriteRune(r)
	}
	res := b.String()
	if len(res) != invitationCodeLen {
		return "", false
	}
	return res, true
}

func checkInvitationUsable(found bool, revokedAt, usedAt *time.Time, expiresAt, now time.Time) error {
	if !found {
		return domain.NotFound(
			apiv3.CodeUnknownInvitation,
			"This code does not match any invitation.",
			"Check the code you received.",
		)
	}
	if revokedAt != nil {
		return domain.NewRefusal(invitationStatusGone, apiv3.CodeInvitationRevoked, "This invitation has been revoked.", "Ask the sender for a new invitation.")
	}
	if usedAt != nil {
		return domain.NewRefusal(invitationStatusGone, apiv3.CodeInvitationUsed, "This invitation has already been used.", "Ask the sender for a new invitation.")
	}
	if !expiresAt.After(now) {
		return domain.NewRefusal(invitationStatusGone, apiv3.CodeInvitationExpired, "This invitation has expired.", "Ask the sender for a new invitation.")
	}
	return nil
}

func checkInvitationOrgActive(orgState string) error {
	if orgState != "active" {
		return domain.NewRefusal(
			invitationStatusGone,
			apiv3.CodeOrganizationSuspend,
			"The organization of this invitation is suspended.",
			"Contact the person who sent the invitation.",
		)
	}
	return nil
}

func validateInvitationShortName(raw, fieldName string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || len([]rune(name)) > invitationNameMax {
		return "", domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("The name must be 1 to %d characters.", invitationNameMax),
			"Enter a valid name.",
			apiv3.FieldProblem{Name: fieldName, Problem: "length"},
		)
	}
	return name, nil
}

func normalizeAndValidateInvitationEmail(raw string) (string, error) {
	e := strings.ToLower(strings.TrimSpace(raw))
	if len(e) < 3 || len(e) > 254 || !invitationEmailRegex.MatchString(e) {
		problem := "format"
		if e == "" {
			problem = "missing"
		}
		return "", domain.InvalidInput(
			apiv3.CodeInvalidField,
			"The e-mail address is missing or malformed.",
			"Enter an address like name@domain.com.",
			apiv3.FieldProblem{Name: "email", Problem: problem},
		)
	}
	return e, nil
}

func stripAccents(s string) string {
	var b strings.Builder
	for _, r := range norm.NFKD.String(s) {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func displayNameKey(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(stripAccents(s))), " ")
}

func proposedNameFromEmail(email string) string {
	local, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(email)), "@")
	parts := invitationNameSplit.Split(local, -1)
	words := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" {
			continue
		}
		runes := []rune(p)
		runes[0] = unicode.ToUpper(runes[0])
		words = append(words, string(runes))
	}
	name := strings.Join(words, " ")
	if name == "" {
		name = local
	}
	if name == "" {
		name = "New Member"
	}
	runes := []rune(name)
	if len(runes) > invitationNameMax {
		name = strings.TrimSpace(string(runes[:invitationNameMax]))
	}
	return name
}

func freeDisplayName(base string, taken []string) string {
	keys := make(map[string]struct{}, len(taken))
	for _, t := range taken {
		keys[displayNameKey(t)] = struct{}{}
	}
	out := base
	for n := 2; ; n++ {
		if _, exists := keys[displayNameKey(out)]; !exists {
			return out
		}
		suffix := fmt.Sprintf(" %d", n)
		runes := []rune(base)
		limit := invitationNameMax - len([]rune(suffix))
		if len(runes) > limit {
			runes = runes[:limit]
		}
		out = strings.TrimRight(string(runes), " ") + suffix
	}
}

func loginFromEmail(email string, taken []string) string {
	local, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(email)), "@")
	base := strings.Trim(invitationNonAlnumRe.ReplaceAllString(strings.ToLower(stripAccents(local)), "-"), "-")
	if len(base) > invitationLoginBaseMax {
		base = strings.Trim(base[:invitationLoginBaseMax], "-")
	}
	if len(base) < 2 {
		if base != "" {
			base = base + "-account"
		} else {
			base = "account"
		}
	}
	already := make(map[string]struct{}, len(taken))
	for _, t := range taken {
		already[strings.ToLower(t)] = struct{}{}
	}
	login := base
	for n := 2; ; n++ {
		if _, exists := already[login]; !exists {
			return login
		}
		login = fmt.Sprintf("%s-%d", base, n)
	}
}
