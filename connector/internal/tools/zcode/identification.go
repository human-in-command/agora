// Ancestry-based identification fallback of a held conversation when the child shell
// no longer has ZCODE_SESSION_ID (environment purged by a subshell, or old ZCode
// < 0.18). Since ZCode 0.18, `zcode app-server` injects ZCODE_SESSION_ID into each
// Bash shell (`THa`/`xHa`). Since one engine may host several conversations of the
// same directory — one of which may wake on its own on a Bash `run_in_background`
// task without appearing in `mt.fins` —, this PID fallback is only published IF the
// directory has no other active conversation (`!Terminated && !Abandoned`). As soon
// as two conversations share the directory, identification goes through `-s` and
// ZCODE_SESSION_ID.
package zcode

// carrierPID: an engine that knows its process (the sentinel's client; a test fake
// can imitate it).
type carrierPID interface{ PID() int }

type engineFolder struct {
	folder string
	mt     *heldEngine
}

// ProcessSessions: contract.ProcessSessions — pid of the held engine → key
// of the only conversation in a connector turn on that directory, only when no other
// active conversation shares the directory's engine.
func (z *ZCode) ProcessSessions() map[int]string {
	out := map[int]string{}
	z.lmu.Lock()
	var activeOnes []*launchedConversation
	for _, r := range z.launchedList {
		if r != nil && !r.Terminated && !r.Abandoned {
			cp := *r
			activeOnes = append(activeOnes, &cp)
		}
	}
	z.lmu.Unlock()

	otherActive := func(folder, session string) bool {
		for _, r := range activeOnes {
			if r.Folder == folder && r.Key != session {
				return true
			}
		}
		return false
	}

	z.holding.mu.Lock()
	engines := make([]engineFolder, 0, len(z.holding.byFolder))
	for folder, mt := range z.holding.byFolder {
		engines = append(engines, engineFolder{folder: folder, mt: mt})
	}
	z.holding.mu.Unlock()
	for _, md := range engines {
		mt := md.mt
		p, ok := mt.m.(carrierPID)
		if !ok || p.PID() <= 0 || !mt.m.Alive() {
			continue
		}
		session := ""
		mt.mu.Lock()
		if len(mt.ends) == 1 {
			for s := range mt.ends {
				session = s
			}
		}
		mt.mu.Unlock()
		if session != "" && !otherActive(md.folder, session) {
			out[p.PID()] = session
		}
	}
	return out
}
