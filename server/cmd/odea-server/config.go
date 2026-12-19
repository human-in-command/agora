package main

import (
	"flag"
	"fmt"
	"io"
	"strings"
	"time"
)

type runMode string

const (
	modeAPI    runMode = "api"
	modeWorker runMode = "worker"
	modeAll    runMode = "all"
)

type deployProfile string

const (
	profileSolo    deployProfile = "solo"
	profileCluster deployProfile = "cluster"
)

type config struct {
	Mode                  runMode
	Profile               deployProfile
	ListenAddr            string
	DatabaseURL           string
	ValkeyAddr            string
	S3Endpoint            string
	S3AccessKey           string
	S3SecretKey           string
	S3Bucket              string
	S3Region              string
	S3UseSSL              bool
	SecretKeyHex          string
	SecretKeyID           string
	PasskeyRPID           string
	PublicURL             string
	StaticDir             string
	BinariesDir           string
	ModelsDir             string
	AutoMigrate           bool
	ShutdownTimeout       time.Duration
	WorkerFastInterval    time.Duration
	SessionExpireAfter    time.Duration
	StuckSessionThreshold time.Duration
	// Location is the instance time zone (ODEA_TIMEZONE, default UTC).
	Location *time.Location
}

// envDuration reads a duration from the environment, or returns def when the
// variable is unset.
func envDuration(getenv func(string) string, key string, def time.Duration) (time.Duration, error) {
	raw := getenv(key)
	if raw == "" {
		return def, nil
	}
	parsed, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("parse %s: %w", key, err)
	}
	return parsed, nil
}

// validateServerOptions checks the execution mode, the deployment profile and
// the duration options, reporting the first problem found.
func validateServerOptions(modeRaw, profileRaw string, shutdown, workerFast, sessionExpiry, stuckThreshold time.Duration) (runMode, deployProfile, error) {
	mode := runMode(modeRaw)
	switch mode {
	case modeAPI, modeWorker, modeAll:
	default:
		return "", "", fmt.Errorf("unsupported mode %q: expected api, worker, or all", modeRaw)
	}

	profile := deployProfile(profileRaw)
	switch profile {
	case profileSolo, profileCluster:
	default:
		return "", "", fmt.Errorf("unsupported profile %q: expected solo or cluster", profileRaw)
	}

	if shutdown <= 0 {
		return "", "", fmt.Errorf("shutdown-timeout must be positive, got %s", shutdown)
	}
	if workerFast < 0 {
		return "", "", fmt.Errorf("worker-fast-interval must not be negative, got %s", workerFast)
	}
	if sessionExpiry < 0 {
		return "", "", fmt.Errorf("session-expiry must not be negative, got %s", sessionExpiry)
	}
	if stuckThreshold < 0 {
		return "", "", fmt.Errorf("stuck-session-threshold must not be negative, got %s", stuckThreshold)
	}
	return mode, profile, nil
}

func parseConfig(args []string, getenv func(string) string) (config, error) {
	defaultMode := getenv("ODEA_MODE")
	if defaultMode == "" {
		defaultMode = string(modeAll)
	}
	defaultProfile := getenv("ODEA_PROFILE")
	if defaultProfile == "" {
		defaultProfile = string(profileSolo)
	}
	defaultListen := getenv("ODEA_LISTEN_ADDR")
	if defaultListen == "" {
		defaultListen = getenv("ODEA_LISTEN")
	}
	if defaultListen == "" {
		defaultListen = "127.0.0.1:8080"
	}
	defaultDB := getenv("ODEA_DATABASE_URL")
	defaultValkey := getenv("ODEA_VALKEY_ADDR")
	defaultS3Endpoint := getenv("ODEA_S3_ENDPOINT")
	defaultS3AccessKey := getenv("ODEA_S3_ACCESS_KEY")
	defaultS3SecretKey := getenv("ODEA_S3_SECRET_KEY")
	defaultS3Bucket := getenv("ODEA_S3_BUCKET")
	if defaultS3Bucket == "" {
		defaultS3Bucket = "agora-attachments"
	}
	defaultS3Region := getenv("ODEA_S3_REGION")
	defaultS3UseSSL := parseBoolEnv(getenv("ODEA_S3_USE_SSL"))
	defaultSecretKeyHex := getenv("ODEA_SECRET_KEY")
	defaultSecretKeyID := getenv("ODEA_SECRET_KEY_ID")
	if defaultSecretKeyID == "" {
		defaultSecretKeyID = "v1"
	}
	defaultPasskeyRPID := getenv("ODEA_PASSKEY_RP_ID")
	defaultPublicURL := getenv("ODEA_PUBLIC_URL")
	defaultStaticDir := getenv("ODEA_STATIC_DIR")
	defaultBinariesDir := getenv("ODEA_BINARIES_DIR")
	defaultModelsDir := getenv("ODEA_MODELS_DIR")
	defaultMigrate := parseBoolEnv(getenv("ODEA_AUTO_MIGRATE"))

	defaultShutdown, err := envDuration(getenv, "ODEA_SHUTDOWN_TIMEOUT", 10*time.Second)
	if err != nil {
		return config{}, err
	}
	defaultWorkerFastInterval, err := envDuration(getenv, "ODEA_WORKER_FAST_INTERVAL", 0)
	if err != nil {
		return config{}, err
	}
	defaultSessionExpiry, err := envDuration(getenv, "ODEA_SESSION_EXPIRY", 0)
	if err != nil {
		return config{}, err
	}
	defaultStuckThreshold, err := envDuration(getenv, "ODEA_STUCK_SESSION_THRESHOLD", 0)
	if err != nil {
		return config{}, err
	}

	defaultTimezone := getenv("ODEA_TIMEZONE")

	fs := flag.NewFlagSet("odea-server", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	modeFlag := fs.String("mode", defaultMode, "server execution mode: api, worker, or all")
	profileFlag := fs.String("profile", defaultProfile, "deployment profile: solo or cluster")
	listenFlag := fs.String("listen", defaultListen, "HTTP listen address")
	dbFlag := fs.String("database-url", defaultDB, "PostgreSQL connection URL")
	valkeyFlag := fs.String("valkey-addr", defaultValkey, "Valkey address (cluster profile)")
	passkeyRPIDFlag := fs.String("passkey-rp-id", defaultPasskeyRPID, "optional WebAuthn passkey relying party ID")
	publicURLFlag := fs.String("public-url", defaultPublicURL, "optional public base URL (guest entry links and WebAuthn passkey origin)")
	staticDirFlag := fs.String("static-dir", defaultStaticDir, "optional directory of web UI static files")
	binariesDirFlag := fs.String("binaries-dir", defaultBinariesDir, "optional directory of published connector binaries and manifests")
	modelsDirFlag := fs.String("models-dir", defaultModelsDir, "optional directory of the instance's own model files (docs/reference/models.md)")
	migrateFlag := fs.Bool("auto-migrate", defaultMigrate, "apply SQL migrations on startup")
	shutdownFlag := fs.Duration("shutdown-timeout", defaultShutdown, "graceful shutdown timeout")
	workerFastFlag := fs.Duration("worker-fast-interval", defaultWorkerFastInterval, "optional fast worker loop interval override")
	sessionExpiryFlag := fs.Duration("session-expiry", defaultSessionExpiry, "optional idle session expiry duration override (default 720h)")
	stuckThresholdFlag := fs.Duration("stuck-session-threshold", defaultStuckThreshold, "optional stuck-session detection threshold override (default 30m)")

	timezoneFlag := fs.String("timezone", defaultTimezone, "IANA time zone of the instance, such as America/Montreal (default UTC)")

	if err := fs.Parse(args); err != nil {
		return config{}, err
	}

	mode, profile, err := validateServerOptions(*modeFlag, *profileFlag, *shutdownFlag, *workerFastFlag, *sessionExpiryFlag, *stuckThresholdFlag)
	if err != nil {
		return config{}, err
	}

	location, err := loadLocation(*timezoneFlag)
	if err != nil {
		return config{}, err
	}

	return config{
		Mode:                  mode,
		Profile:               profile,
		ListenAddr:            *listenFlag,
		DatabaseURL:           strings.TrimSpace(*dbFlag),
		ValkeyAddr:            strings.TrimSpace(*valkeyFlag),
		S3Endpoint:            strings.TrimSpace(defaultS3Endpoint),
		S3AccessKey:           strings.TrimSpace(defaultS3AccessKey),
		S3SecretKey:           strings.TrimSpace(defaultS3SecretKey),
		S3Bucket:              strings.TrimSpace(defaultS3Bucket),
		S3Region:              strings.TrimSpace(defaultS3Region),
		S3UseSSL:              defaultS3UseSSL,
		SecretKeyHex:          strings.TrimSpace(defaultSecretKeyHex),
		SecretKeyID:           strings.TrimSpace(defaultSecretKeyID),
		PasskeyRPID:           strings.TrimSpace(*passkeyRPIDFlag),
		PublicURL:             strings.TrimRight(strings.TrimSpace(*publicURLFlag), "/"),
		StaticDir:             strings.TrimSpace(*staticDirFlag),
		BinariesDir:           strings.TrimSpace(*binariesDirFlag),
		ModelsDir:             strings.TrimSpace(*modelsDirFlag),
		AutoMigrate:           *migrateFlag,
		ShutdownTimeout:       *shutdownFlag,
		WorkerFastInterval:    *workerFastFlag,
		SessionExpireAfter:    *sessionExpiryFlag,
		StuckSessionThreshold: *stuckThresholdFlag,
		Location:              location,
	}, nil
}

// loadLocation resolves the instance time zone. An unknown name stops the
// startup: a silent fallback would fire wake-ups at the wrong hour.
func loadLocation(raw string) (*time.Location, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return time.UTC, nil
	}
	// time.LoadLocation takes "Local" for the host's zone, which is not an IANA name.
	if strings.EqualFold(name, "local") {
		return nil, fmt.Errorf("unknown ODEA_TIMEZONE %q: expected an IANA name such as Europe/London", name)
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("unknown ODEA_TIMEZONE %q: expected an IANA name such as Europe/London: %w", name, err)
	}
	return loc, nil
}

func parseBoolEnv(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}
