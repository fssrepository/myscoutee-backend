package algorithm

import (
	"cmp"
	"slices"
	"unicode/utf16"

	"github.com/fssrepository/myscoutee-backend/go/domain/affinity/api"
)

// StableGroupPlanner keeps the strongest observation for each undirected pair.
type StableGroupPlanner struct {
	Weights map[string]map[string]float64
	Blocked Pairs
	Met     Pairs
	Genders map[string]string
}

type Pairs map[string]map[string]bool

func (pairs Pairs) Add(a, b string) {
	if a == b || a == "" || b == "" {
		return
	}
	if pairs[a] == nil {
		pairs[a] = map[string]bool{}
	}
	if pairs[b] == nil {
		pairs[b] = map[string]bool{}
	}
	pairs[a][b], pairs[b][a] = true, true
}

// Restrict only this batch. The stored affinities remain intact.
func (p *StableGroupPlanner) Restrict(blocked, met Pairs) {
	p.Blocked, p.Met = blocked, met
	if met != nil {
		for a, neighbors := range p.Weights {
			for b := range neighbors {
				if !met[a][b] {
					delete(neighbors, b)
				}
			}
		}
	}
	for a, neighbors := range blocked {
		for b := range neighbors {
			delete(p.Weights[a], b)
		}
	}
}

func (p StableGroupPlanner) Compatible(id string, group []string, departing string) bool {
	if len(p.Blocked[id]) == 0 && p.Met == nil {
		return true
	}
	for _, other := range group {
		if other != departing && (p.Blocked[id][other] || p.Met != nil && !p.Met[id][other]) {
			return false
		}
	}
	return true
}

func GenderQuota(size int, extra bool) int {
	if extra {
		return (size + 1) / 2
	}
	return size / 2
}

func (p StableGroupPlanner) ValidPairs(group []string) bool {
	if len(p.Blocked) == 0 && p.Met == nil {
		return true
	}
	for i, id := range group {
		if !p.Compatible(id, group[:i], "") {
			return false
		}
	}
	return true
}

func (p StableGroupPlanner) Valid(group []string) bool {
	if !p.ValidPairs(group) {
		return false
	}
	if p.Genders == nil {
		return true
	}
	men, women := 0, 0
	for _, id := range group {
		switch p.Genders[id] {
		case "man":
			men++
		case "woman":
			women++
		default:
			return false
		}
	}
	return men == women
}

func NewPlanner(snapshot *api.GraphSnapshot) StableGroupPlanner {
	p := StableGroupPlanner{Weights: map[string]map[string]float64{}}
	for _, id := range snapshot.Users {
		p.Weights[id] = map[string]float64{}
	}
	for _, edge := range snapshot.Edges {
		a, b := edge.Left, edge.Right
		if a == b || a == "" || b == "" || edge.Weight <= 0 {
			continue
		}
		if p.Weights[a] == nil {
			p.Weights[a] = map[string]float64{}
		}
		if p.Weights[b] == nil {
			p.Weights[b] = map[string]float64{}
		}
		weight := max(p.Weights[a][b], edge.Weight)
		p.Weights[a][b], p.Weights[b][a] = weight, weight
	}
	return p
}

func CompareIDs(a, b string) int {
	return slices.Compare(utf16.Encode([]rune(a)), utf16.Encode([]rune(b)))
}

type inviteScore struct {
	anchor, selected, degree float64
}

// The priority job allows partial batches and has no type quotas.
func (p StableGroupPlanner) PlanInviteBatch(candidates, locked []string, limit int) []string {
	anchors, pool := map[string]int{}, map[string]int{}
	for i, id := range locked {
		if p.Weights[id] != nil {
			anchors[id] = i + 1
		}
	}
	for i, id := range candidates {
		if p.Weights[id] != nil && anchors[id] == 0 && p.Compatible(id, locked, "") {
			pool[id] = i + 1
		}
	}
	scores := map[string]*inviteScore{}
	for id := range pool {
		score := &inviteScore{}
		neighbors := make([]string, 0, len(p.Weights[id]))
		for other := range p.Weights[id] {
			if anchors[other] > 0 || pool[other] > 0 {
				neighbors = append(neighbors, other)
			}
		}
		// Keep the addition order stable even when the map seed changes.
		position := func(id string) int {
			if n := anchors[id]; n > 0 {
				return n
			}
			return len(locked) + pool[id]
		}
		slices.SortFunc(neighbors, func(a, b string) int { return cmp.Compare(position(a), position(b)) })
		for _, other := range neighbors {
			if anchors[other] > 0 {
				score.anchor += p.Weights[id][other]
			} else {
				score.degree += p.Weights[id][other]
			}
		}
		scores[id] = score
	}
	result := []string{}
	var seats map[string]int
	if p.Genders != nil {
		size := limit + len(locked)
		quota := GenderQuota(size, false)
		seats = map[string]int{"man": quota, "woman": quota}
		for _, id := range locked {
			seats[p.Genders[id]]--
		}
	}
	for len(result) < limit && len(scores) > 0 {
		best, highest := "", 0.0
		for id, s := range scores {
			if seats != nil && seats[p.Genders[id]] <= 0 {
				continue
			}
			if len(result) == 0 && len(anchors) == 0 {
				if s.degree <= 0 {
					continue
				}
			} else if s.anchor <= 0 && s.selected <= 0 {
				continue
			}
			score := s.anchor*100 + s.selected*10 + s.degree
			if best == "" || score > highest || score == highest && CompareIDs(id, best) < 0 {
				best, highest = id, score
			}
		}
		if best == "" {
			break
		}
		result = append(result, best)
		delete(scores, best)
		if seats != nil {
			seats[p.Genders[best]]--
		}
		for other := range p.Blocked[best] {
			delete(scores, other)
		}
		if p.Met != nil {
			for other := range scores {
				if !p.Met[best][other] {
					delete(scores, other)
				}
			}
		}
		for other, w := range p.Weights[best] {
			if s := scores[other]; s != nil {
				s.selected += w
			}
		}
	}
	return result
}

// GroupRange describes one explicitly configured room.
type GroupRange struct{ Min, Max int }
type component struct {
	ids    []string
	weight float64
}

func (p StableGroupPlanner) components(pool []string) []component {
	available := map[string]bool{}
	for _, id := range pool {
		available[id] = true
	}
	var result []component
	for _, root := range pool {
		if !available[root] {
			continue
		}
		delete(available, root)
		ids := []string{root}
		for i := 0; i < len(ids); i++ {
			for other := range p.Weights[ids[i]] {
				if available[other] {
					delete(available, other)
					ids = append(ids, other)
				}
			}
		}
		if len(ids) < 2 {
			continue
		}
		slices.SortFunc(ids, CompareIDs)
		weight := 0.0
		inside := map[string]bool{}
		for _, id := range ids {
			inside[id] = true
		}
		for _, id := range ids {
			delete(inside, id)
			edges := []string{}
			for other := range p.Weights[id] {
				if inside[other] {
					edges = append(edges, other)
				}
			}
			slices.SortFunc(edges, CompareIDs)
			for _, other := range edges {
				weight += p.Weights[id][other]
			}
		}
		result = append(result, component{ids, weight})
	}
	slices.SortFunc(result, compareComponents)
	return result
}

func compareComponents(a, b component) int {
	if n := cmp.Compare(len(a.ids), len(b.ids)); n != 0 {
		return n
	}
	if n := cmp.Compare(b.weight, a.weight); n != 0 {
		return n
	}
	return CompareIDs(a.ids[0], b.ids[0])
}

// Removing people can split only their own connected component. Keep the
// input slice immutable so a failed branch can retry another room size.
func (p StableGroupPlanner) withoutGroup(parts []component, index int, selected []string) []component {
	ids := parts[index].ids
	if len(ids)-len(selected) < 2 {
		if index == 0 {
			return parts[1:]
		}
		if index == len(parts)-1 {
			return parts[:index]
		}
	}
	rest := make([]string, 0, len(ids)-len(selected))
	for _, id := range ids {
		if !slices.Contains(selected, id) {
			rest = append(rest, id)
		}
	}
	split := p.components(rest)
	if len(parts) == 1 {
		return split
	}
	next := make([]component, 0, len(parts)-1+len(split))
	for i, part := range parts {
		if i == index {
			continue
		}
		for len(split) > 0 && compareComponents(split[0], part) < 0 {
			next = append(next, split[0])
			split = split[1:]
		}
		next = append(next, part)
	}
	return append(next, split...)
}

func (p StableGroupPlanner) targetRooms(parts []component, available int, ranges []GroupRange, minimum int) ([][]string, bool) {
	if len(ranges) == 0 {
		return [][]string{}, true
	}
	r := ranges[0]
	lower := max(2, r.Min)
	remaining := minimum - lower
	// Do not enumerate permutations of disconnected rooms when there
	// cannot be enough usable seats for the remainder of this branch.
	if len(parts) > 1 {
		usable := 0
		for _, part := range parts {
			usable += len(part.ids)
			if usable >= minimum {
				break
			}
		}
		if usable < minimum {
			return nil, false
		}
	}
	for index, c := range parts {
		limit := min(r.Max, len(c.ids), available-remaining)
		if limit < lower {
			continue
		}
		// Smaller rooms can reuse the prefix unless a quota changes.
		selected := p.PlanInviteBatch(c.ids, nil, limit)
		for size := len(selected); size >= lower; size-- {
			if p.Genders != nil && size%2 != 0 {
				continue
			}
			if p.Genders != nil && !p.Valid(selected[:size]) {
				smaller := p.PlanInviteBatch(c.ids, nil, size)
				if len(smaller) < size || !p.Valid(smaller) {
					continue
				}
				selected = smaller
			}
			if len(ranges) == 1 {
				return [][]string{slices.Clone(selected[:size])}, true
			}
			next := p.withoutGroup(parts, index, selected[:size])
			if tail, ok := p.targetRooms(next, available-size, ranges[1:], remaining); ok {
				return append([][]string{slices.Clone(selected[:size])}, tail...), true
			}
		}
	}
	return nil, false
}

func (p StableGroupPlanner) GroupWeight(id string, group []string) float64 {
	total := 0.0
	for _, other := range group {
		if id != other {
			total += p.Weights[id][other]
		}
	}
	return total
}

func (p StableGroupPlanner) swapPair(left, right []string, kinds map[string]string) bool {
	best, i, j := 0.0, -1, -1
	for a, x := range left {
		for b, y := range right {
			if kinds[x] != kinds[y] || p.Genders[x] != p.Genders[y] || !p.Compatible(y, left, x) || !p.Compatible(x, right, y) {
				continue
			}
			gainA := p.GroupWeight(y, left) - p.Weights[x][y] - p.GroupWeight(x, left)
			gainB := p.GroupWeight(x, right) - p.Weights[y][x] - p.GroupWeight(y, right)
			if gainA+gainB > best {
				best, i, j = gainA+gainB, a, b
			}
		}
	}
	if i < 0 {
		return false
	}
	left[i], right[j] = right[j], left[i]
	return true
}

// PlanGroups uses the longest feasible prefix of the requested room sizes.
// It returns only connected groups before the scheduler applies its coverage rule.
func (p StableGroupPlanner) PlanGroups(users []string, ranges []GroupRange, kinds map[string]string) [][]string {
	pool := []string{}
	seen := map[string]bool{}
	for _, id := range users {
		if p.Weights[id] != nil && !seen[id] && (p.Genders == nil || p.Genders[id] == "man" || p.Genders[id] == "woman") {
			seen[id] = true
			pool = append(pool, id)
		}
	}
	slices.SortFunc(pool, CompareIDs)
	minimum := 0
	for _, r := range ranges {
		minimum += max(2, r.Min)
	}
	parts := p.components(pool)
	var groups [][]string
	for n := len(ranges); n > 0; n-- {
		if len(pool) >= minimum {
			if plan, ok := p.targetRooms(parts, len(pool), ranges[:n], minimum); ok {
				groups = plan
				break
			}
		}
		minimum -= max(2, ranges[n-1].Min)
	}
	p.improve(groups, kinds)
	for _, group := range groups {
		slices.SortFunc(group, CompareIDs)
	}
	return groups
}

// A strictly improving swap needs a positive edge between the rooms.
// After a swap, refresh the two assignments and resume in the original order.
func (p StableGroupPlanner) improve(groups [][]string, kinds map[string]string) {
	if len(groups) < 2 {
		return
	}
	owner := map[string]int{}
	update := func(i int) {
		for _, id := range groups[i] {
			owner[id] = i
		}
	}
	for i := range groups {
		update(i)
	}
	var neighbors []int
	seen := make([]int, len(groups))
	stamp := 0
	for pass := 0; pass < 5; pass++ {
		changed := false
		for i, left := range groups {
			after := i
			for after < len(groups)-1 {
				neighbors = neighbors[:0]
				stamp++
				for _, id := range left {
					for other := range p.Weights[id] {
						j := owner[other]
						if j > after && seen[j] != stamp {
							seen[j] = stamp
							neighbors = append(neighbors, j)
						}
					}
				}
				slices.Sort(neighbors)
				previous := after
				for _, j := range neighbors {
					if p.swapPair(left, groups[j], kinds) {
						update(i)
						update(j)
						changed = true
						after = j
						break
					}
				}
				if previous == after {
					break
				}
			}
		}
		if !changed {
			break
		}
	}
}
