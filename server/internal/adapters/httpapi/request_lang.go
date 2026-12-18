package httpapi

import (
	"net/http"
	"strings"
)

func detectRequestLang(r *http.Request) string {
	al := strings.ToLower(strings.TrimSpace(r.Header.Get("Accept-Language")))
	if strings.HasPrefix(al, "fr") {
		return "fr"
	}
	return "en"
}
