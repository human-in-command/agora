package machine

// Pair, Row, the bounds and the default exclusions are used outside
// `machine` (internal/connector, internal/installation) on the three
// systems; they stay declared here, without a build tag (discovery itself:
// discovery.go on Unix, decouverte_windows*.go).

// Bounds and defaults (agora_machine.py).
const (
	DiscoveryS    = 60.0 // it was 600 s before; a scan costs about 25 ms of CPU
	MinDiscoveryS = 60.0
	Depth         = 4
	MaxDepth      = 8
	MaxVisits     = 20000
	MaxEntries    = 500
)

// Default exclusions.
var Exclusions = []string{"node_modules", "__pycache__", "venv", "site-packages", "snap", "target",
	"dist", "build", "vendor", "Trash", "lost+found"}

// Pair: a name and a path, in order.
type Pair struct{ Name, Path string }

// Row: a discovered repository.
type Row struct {
	Name      string
	Path      string
	Source    string // configuration | session | racine
	ToApprove bool
}
