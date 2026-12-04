package reaper

// Windows: no zombies (a finished process only keeps its handle, closed by
// Go's garbage collector), and the update restarts with a new process, not
// with exec: nothing to reap.
func children() []int { return nil }

func waitNonBlocking(int) bool { return true }
