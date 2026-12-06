package installation

// The local confirmation page: HTML, CSS and JS embedded, without external
// library or resource; a server on 127.0.0.1 only, ephemeral port.
//
// Security:
//   - the code in the URL (128 bits, crypto/rand) is used ONCE: it is exchanged for an HttpOnly, SameSite=Strict cookie, whose name carries the port; any request without this cookie returns 403;
//   - the Host header must be exactly 127.0.0.1:<port> (DNS rebinding), and Origin identical on each POST (CSRF);
//   - 15 min at most, 2 min without user activity; stops as soon as the application of the choices is finished and its summary served;
//   - no secret in the page: neither token, nor Agora installation code, nor account key (accounts: label and masked identifier).

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"agora/connector/internal/config"
	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
)

//go:embed page/index.html page/style.css page/app.js
var pageFiles embed.FS

// Durations of the page.
const (
	PageDuration   = 15 * time.Minute
	PageInactivity = 2 * time.Minute
)

// envDuration: a duration shortened by the environment (trials; `brut` comes
// from `config.Read()`, with no `os.Getenv` here), never lengthened beyond
// the default.
func envDuration(raw string, fallback time.Duration) time.Duration {
	if v, err := strconv.Atoi(raw); err == nil && v > 0 {
		if d := time.Duration(v) * time.Second; d < fallback {
			return d
		}
	}
	return fallback
}

// Outcome: how the page ended.
type Outcome int

const (
	OutcomeValidated Outcome = iota // validated, choices applied (see the progress)
	OutcomeExpired                  // 15 min passed without validation
	OutcomeInactive                 // 2 min without activity
	OutcomeError                    // the local server could not run
)

// Page: the server of the local page.
type Page struct {
	Detection *Detection
	// Apply: called once, at validation, in its goroutine; it fills the
	// progress and finishes it.
	Apply      func(Decisions, *Progress)
	Progress   *Progress
	Duration   time.Duration
	Inactivity time.Duration

	mu         sync.Mutex
	code       string
	servedCode bool
	token      string
	host       string
	origin     string
	cookie     string
	start      time.Time
	activity   time.Time
	validated  bool
	reportRead time.Time
	end        chan Outcome
}

func randomHex() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand does not fail on a healthy system
	}
	return hex.EncodeToString(b)
}

func equal(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// Listen: opens the port (127.0.0.1 only); returns the address to open.
func (p *Page) Listen() (net.Listener, string, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, "", err
	}
	a, ok := l.Addr().(*net.TCPAddr)
	if !ok || !a.IP.IsLoopback() || a.IP.To4() == nil || !a.IP.Equal(net.IPv4(127, 0, 0, 1)) {
		l.Close()
		return nil, "", errors.New("local page only listens on 127.0.0.1")
	}
	p.code, p.token = randomHex(), randomHex()
	p.host = fmt.Sprintf("127.0.0.1:%d", a.Port)
	p.origin = "http://" + p.host
	p.cookie = fmt.Sprintf("agora_installation_%d", a.Port)
	if p.Duration == 0 {
		p.Duration = envDuration(config.Read().PageDurationS, PageDuration)
	}
	if p.Inactivity == 0 {
		p.Inactivity = envDuration(config.Read().PageIdleS, PageInactivity)
	}
	if p.Progress == nil {
		p.Progress = &Progress{}
	}
	p.end = make(chan Outcome, 1)
	return l, p.origin + "/?c=" + p.code, nil
}

// Serve: serves until the end (validated and summary served, expired,
// inactive).
func (p *Page) Serve(l net.Listener) Outcome {
	p.mu.Lock()
	p.start, p.activity = time.Now(), time.Now()
	p.mu.Unlock()
	srv := &http.Server{Handler: p, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
			p.finish(OutcomeError)
		}
	}()
	go p.watchOver()
	issue := <-p.end
	ctx, end := context.WithTimeout(context.Background(), 2*time.Second)
	defer end()
	_ = srv.Shutdown(ctx)
	return issue
}

func (p *Page) finish(i Outcome) {
	select {
	case p.end <- i:
	default:
	}
}

func (p *Page) watchOver() {
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for range t.C {
		p.mu.Lock()
		validated, start, act, read := p.validated, p.start, p.activity, p.reportRead
		p.mu.Unlock()
		switch {
		case validated:
			// Stop as soon as the summary has been served, or 10 s after the
			// end if the page has not read it again (tab closed).
			if p.Progress.Finished() {
				if !read.IsZero() || time.Since(act) > 10*time.Second {
					p.finish(OutcomeValidated)
					return
				}
			}
		case time.Since(start) > p.Duration:
			p.finish(OutcomeExpired)
			return
		case time.Since(act) > p.Inactivity:
			p.finish(OutcomeInactive)
			return
		}
	}
}

func refuse(w http.ResponseWriter, status int, reason string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	io.WriteString(w, reason+"\n")
}

func (p *Page) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	if r.Host != p.host {
		refuse(w, http.StatusForbidden, "host refused")
		return
	}
	if r.Method == http.MethodPost && r.Header.Get("Origin") != p.origin {
		refuse(w, http.StatusForbidden, "origin refused")
		return
	}
	// The exchange of the code for the cookie, only once.
	if r.URL.Path == "/" && r.URL.Query().Has("c") {
		p.mu.Lock()
		ok := !p.servedCode && equal(r.URL.Query().Get("c"), p.code)
		if ok {
			p.servedCode, p.activity = true, time.Now()
		}
		p.mu.Unlock()
		if !ok {
			refuse(w, http.StatusForbidden, "code refused (single-use): rerun agora install")
			return
		}
		http.SetCookie(w, &http.Cookie{Name: p.cookie, Value: p.token, Path: "/", HttpOnly: true,
			SameSite: http.SameSiteStrictMode})
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	ck, err := r.Cookie(p.cookie)
	if err != nil || !equal(ck.Value, p.token) {
		refuse(w, http.StatusForbidden, "access refused: open the URL printed by agora install")
		return
	}
	p.mu.Lock()
	p.activity = time.Now()
	p.mu.Unlock()
	switch {
	case r.Method == http.MethodGet && (r.URL.Path == "/" || r.URL.Path == "/style.css" || r.URL.Path == "/app.js"):
		p.static(w, r.URL.Path)
	case r.Method == http.MethodGet && r.URL.Path == "/api/detection":
		p.json(w, http.StatusOK, map[string]any{"detection": p.Detection,
			"reste_s": int(time.Until(p.start.Add(p.Duration)).Seconds()), "inactivite_s": int(p.Inactivity.Seconds())})
	case r.Method == http.MethodGet && r.URL.Path == "/api/avancement":
		v := p.Progress.View()
		if v.Finished {
			p.mu.Lock()
			p.reportRead = time.Now()
			p.mu.Unlock()
		}
		p.json(w, http.StatusOK, v)
	case r.Method == http.MethodGet && r.URL.Path == "/api/verifier-nom":
		// The name said free, existing ("Remplacer la machine X") or linked,
		// before validation.
		p.checkName(w, r.URL.Query().Get("machine"))
	case r.Method == http.MethodPost && r.URL.Path == "/api/signe":
		p.json(w, http.StatusOK, map[string]bool{"ok": true})
	case r.Method == http.MethodPost && r.URL.Path == "/api/valider":
		p.validate(w, r)
	default:
		refuse(w, http.StatusNotFound, "not found")
	}
}

func (p *Page) static(w http.ResponseWriter, path string) {
	name, kindName := "page/index.html", "text/html; charset=utf-8"
	switch path {
	case "/style.css":
		name, kindName = "page/style.css", "text/css; charset=utf-8"
	case "/app.js":
		name, kindName = "page/app.js", "text/javascript; charset=utf-8"
	}
	b, err := pageFiles.ReadFile(name)
	if err != nil {
		refuse(w, http.StatusInternalServerError, "page missing from binary")
		return
	}
	w.Header().Set("Content-Type", kindName)
	w.Write(b)
}

func (p *Page) json(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type validation struct {
	Machine   string   `json:"machine"`
	Unchecked []string `json:"decoches"`
	// Checked: the elements unticked by default that the user ticks (the old
	// installation).
	Checked []string `json:"coches"`
	Replace bool     `json:"remplacer"`
}

func (p *Page) checkName(w http.ResponseWriter, name string) {
	if p.Detection.Enrolled || p.Detection.verify == nil {
		p.json(w, http.StatusOK, map[string]any{"machine": name, "etat": NameUnverifiable, "message": ""})
		return
	}
	if !ValidMachineName(name) {
		p.json(w, http.StatusOK, NameCheck{Machine: name, State: NameUnverifiable,
			Message: "invalid name: " + NameRule})
		return
	}
	p.json(w, http.StatusOK, p.Detection.verify(name))
}

func (p *Page) validate(w http.ResponseWriter, r *http.Request) {
	var v validation
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&v); err != nil {
		p.json(w, http.StatusBadRequest, map[string]string{"erreur": "unreadable request"})
		return
	}
	name := ""
	if !p.Detection.Enrolled {
		name = v.Machine
		if !ValidMachineName(name) {
			p.json(w, http.StatusUnprocessableEntity, map[string]string{"erreur": "invalid machine name: " + NameRule})
			return
		}
	}
	dc, err := Uncheck(p.Detection, v.Unchecked, name)
	if err == nil {
		err = Check(p.Detection, &dc, v.Checked)
	}
	if err != nil {
		p.json(w, http.StatusUnprocessableEntity, map[string]string{"erreur": err.Error()})
		return
	}
	dc.Replace = v.Replace && !p.Detection.Enrolled
	p.mu.Lock()
	already := p.validated
	p.validated = true
	p.mu.Unlock()
	if already {
		p.json(w, http.StatusConflict, map[string]string{"erreur": "already validated"})
		return
	}
	go p.Apply(dc, p.Progress)
	p.json(w, http.StatusAccepted, map[string]string{"etat": "en_cours"})
}

// Display: can a browser be opened here? Not over SSH, nor without a
// graphical display (capability of the machine).
func Display(m contract.Machine) bool {
	if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" {
		return false
	}
	return m.GraphicalDisplay()
}

// OpenBrowser: xdg-open, open or rundll32, detached.
// AGORA_NAVIGATEUR=aucun: nothing (the address is written on the terminal).
func OpenBrowser(address string) error {
	if config.Read().Browser == "aucun" {
		return errors.New("browser not opened (AGORA_NAVIGATEUR=aucun)")
	}
	cmd := machine.BrowserCommand(address)
	cmd.Stdout, cmd.Stderr = nil, nil
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
