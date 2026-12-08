package domain

import "sort"

// FoldResult holds the result of folding handoff chains into single nodes.
//
//   - Head maps every seen session ID to the most recent session ID in its chain
//     among the seen set (itself if nothing follows it).
//   - Root maps every seen session ID to the oldest session ID in its lineage
//     (a stable node key across subsequent handoffs).
//   - HandedOff maps each head session ID to the number of handoffs in its full
//     lineage, including predecessors before the current window.
//   - Folded maps each head session ID to the other seen session IDs in its
//     chain, sorted in ascending order.
type FoldResult struct {
	Head      map[int64]int64
	Root      map[int64]int64
	HandedOff map[int64]int
	Folded    map[int64][]int64
}

// Lineage returns sid followed by its predecessors back to the root.
// If precedent contains a cycle, traversal stops at the first repeated ID.
func Lineage(precedent map[int64]int64, sid int64) []int64 {
	out := []int64{sid}
	seen := map[int64]struct{}{sid: {}}
	for {
		prev, ok := precedent[out[len(out)-1]]
		if !ok || prev <= 0 {
			break
		}
		if _, dup := seen[prev]; dup {
			break
		}
		out = append(out, prev)
		seen[prev] = struct{}{}
	}
	return out
}

func lineageRoot(precedent map[int64]int64, sid int64) int64 {
	line := Lineage(precedent, sid)
	last := line[len(line)-1]
	if prev, ok := precedent[last]; ok && prev > 0 {
		// Cycle detected: pick the smallest ID in the lineage so every link
		// in the cycle resolves to the exact same stable root.
		minID := line[0]
		for _, id := range line[1:] {
			if id < minID {
				minID = id
			}
		}
		return minID
	}
	return last
}

// FoldChains groups seen session IDs by handoff chain (same lineage root).
// The head of each group is the largest session ID (most recent).
func FoldChains(precedent map[int64]int64, seen []int64) FoldResult {
	unique := make([]int64, 0, len(seen))
	seenSet := make(map[int64]struct{}, len(seen))
	for _, sid := range seen {
		if _, ok := seenSet[sid]; ok {
			continue
		}
		seenSet[sid] = struct{}{}
		unique = append(unique, sid)
	}

	root := make(map[int64]int64, len(unique))
	groups := make(map[int64][]int64, len(unique))
	for _, sid := range unique {
		r := lineageRoot(precedent, sid)
		root[sid] = r
		groups[r] = append(groups[r], sid)
	}

	head := make(map[int64]int64, len(unique))
	handedOff := make(map[int64]int, len(groups))
	folded := make(map[int64][]int64, len(groups))

	for _, members := range groups {
		headID := members[0]
		for _, sid := range members[1:] {
			if sid > headID {
				headID = sid
			}
		}
		for _, sid := range members {
			head[sid] = headID
		}
		handedOff[headID] = len(Lineage(precedent, headID)) - 1
		others := make([]int64, 0, len(members)-1)
		for _, sid := range members {
			if sid != headID {
				others = append(others, sid)
			}
		}
		sort.Slice(others, func(i, j int) bool { return others[i] < others[j] })
		folded[headID] = others
	}

	return FoldResult{
		Head:      head,
		Root:      root,
		HandedOff: handedOff,
		Folded:    folded,
	}
}

// AccumulateCounts maps each counter key through keyFn and sums colliding values.
func AccumulateCounts[K comparable](counter map[K]int, keyFn func(K) K) map[K]int {
	out := make(map[K]int, len(counter))
	for k, n := range counter {
		k2 := keyFn(k)
		out[k2] += n
	}
	return out
}

// AccumulateSeries maps each series key through keyFn and adds colliding slices element-wise.
func AccumulateSeries[K comparable](series map[K][]int, keyFn func(K) K) map[K][]int {
	out := make(map[K][]int, len(series))
	for k, s := range series {
		k2 := keyFn(k)
		if existing, ok := out[k2]; ok {
			n := len(existing)
			if len(s) < n {
				n = len(s)
			}
			for i := 0; i < n; i++ {
				existing[i] += s[i]
			}
		} else {
			cp := make([]int, len(s))
			copy(cp, s)
			out[k2] = cp
		}
	}
	return out
}
