package connector

// The wake-up of the update loop when Agora says a different served version
// — once per said version, never for nothing.

import "testing"

func TestSayServedVersionOncePerVersion(t *testing.T) {
	c := &Connector{updateWake: make(chan struct{}, 1)}
	c.SayServedVersion("") // nothing said: no wake-up
	select {
	case <-c.UpdateWakeup():
		t.Fatal("vide : rien à dire")
	default:
	}
	c.SayServedVersion("0.1.92")
	select {
	case <-c.UpdateWakeup():
	default:
		t.Fatal("une version dite : réveil attendu")
	}
	c.SayServedVersion("0.1.92") // already said: no second wake-up
	select {
	case <-c.UpdateWakeup():
		t.Fatal("déjà dite : un seul réveil par version")
	default:
	}
	c.SayServedVersion("0.1.93") // the next one: wake-up again
	select {
	case <-c.UpdateWakeup():
	default:
		t.Fatal("une nouvelle version : réveil attendu")
	}
}
