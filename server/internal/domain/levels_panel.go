package domain

import "time"

// LevelsPanelLaunch is one recent session launch of the levels panel (handoffs
// are listed apart). Level is "" when a model was imposed.
type LevelsPanelLaunch struct {
	ActionID       int64
	At             time.Time
	Name           string
	Level          string
	RequestedLevel string
	Model          string
	Effort         string
	Fallback       bool
	ThreadID       *int64
	SessionID      *int64
}

// LevelsPanelHandoff is one recent completed handoff of the levels panel.
// SessionID is the successor; ThreadID, the open thread it was last active in.
type LevelsPanelHandoff struct {
	HandoffID  int64
	At         time.Time
	Name       string
	Trigger    string
	FromModel  string
	FromEffort string
	ToModel    string
	ToEffort   string
	ThreadID   *int64
	SessionID  *int64
}

// LevelsPanelSession is one open session, to say who works at which level.
type LevelsPanelSession struct {
	ID             int64
	Code           string
	Name           string
	Tool           string
	Model          string
	Effort         string
	RequestedLevel string
}
