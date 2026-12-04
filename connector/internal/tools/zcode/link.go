// Recognizing a conversation the connector created.
package zcode

// nascentHold: `cle` is a conversation held by the connector (created by its
// session/create, not ended): its directory; "" otherwise.
func (z *ZCode) nascentHold(key string) string {
	z.lmu.Lock()
	defer z.lmu.Unlock()
	r := z.byKey(key)
	if r == nil || r.Terminated || !r.Hold {
		return ""
	}
	return r.Folder
}

// WokenByConnector: contract.ConnectorWakeup — the conversation was
// spawned by the connector, and is not ended.
func (z *ZCode) WokenByConnector(key string) bool {
	z.lmu.Lock()
	defer z.lmu.Unlock()
	r := z.byKey(key)
	return r != nil && !r.Terminated
}
