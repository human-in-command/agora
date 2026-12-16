package httpapi

type passkeyLoginOptionsResponseJSON struct {
	Ceremony string                  `json:"ceremony"`
	Options  passkeyLoginOptionsJSON `json:"options"`
}

type passkeyLoginOptionsJSON struct {
	Challenge        string `json:"challenge"`
	Timeout          int    `json:"timeout"`
	RPID             string `json:"rpId"`
	UserVerification string `json:"userVerification"`
}

type passkeyLoginResultJSON struct {
	Authenticated bool                 `json:"authenticated"`
	ExpiresInS    int                  `json:"expires_in_s"`
	User          passkeyLoginUserJSON `json:"user"`
}

type passkeyLoginUserJSON struct {
	ID            int64  `json:"id"`
	Login         string `json:"login"`
	DisplayName   string `json:"display_name"`
	Email         string `json:"email"`
	PlatformAdmin bool   `json:"platform_admin"`
	CodeCourt     bool   `json:"code_court"`
}

type passkeyRegisterOptionsResponseJSON struct {
	Ceremony string                     `json:"ceremony"`
	Options  passkeyRegisterOptionsJSON `json:"options"`
}

type passkeyRegisterOptionsJSON struct {
	RP                     passkeyRPJSON                     `json:"rp"`
	User                   passkeyUserJSON                   `json:"user"`
	Challenge              string                            `json:"challenge"`
	PubKeyCredParams       []passkeyCredParamJSON            `json:"pubKeyCredParams"`
	Timeout                int                               `json:"timeout"`
	AuthenticatorSelection passkeyAuthenticatorSelectionJSON `json:"authenticatorSelection"`
	Attestation            string                            `json:"attestation"`
	ExcludeCredentials     []passkeyExcludeCredentialJSON    `json:"excludeCredentials"`
}

type passkeyRPJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type passkeyUserJSON struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
}

type passkeyCredParamJSON struct {
	Type string `json:"type"`
	Alg  int    `json:"alg"`
}

type passkeyAuthenticatorSelectionJSON struct {
	ResidentKey      string `json:"residentKey"`
	UserVerification string `json:"userVerification"`
}

type passkeyExcludeCredentialJSON struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

type passkeyIDLabelJSON struct {
	ID    int64  `json:"id"`
	Label string `json:"label"`
}

type passkeyWithdrawJSON struct {
	ID        int64 `json:"id"`
	Withdrawn bool  `json:"withdrawn"`
}

type passkeyAlertSeenJSON struct {
	OK bool  `json:"ok"`
	ID int64 `json:"id"`
}
