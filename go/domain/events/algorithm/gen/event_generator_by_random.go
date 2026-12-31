package gen

import (
	"github.com/fssrepository/myscoutee-backend/go/domain/events/algorithm"
	"slices"
)

type GroupTarget struct {
	GroupID, OwnerID string
	Range            algorithm.GroupRange
	Locked           []string
	Ordinal          int
}
type GroupPlan struct {
	Target  GroupTarget
	Members []string
}

// Exact assignments can fill seats without an affinity edge. Still respect
// the same conflicts and quotas when walking candidates in stable order.
func fallbackMembers(p algorithm.StableGroupPlanner, candidates, locked []string, size int) []string {
	if len(p.Blocked) == 0 && p.Genders == nil && p.Met == nil {
		return candidates[:min(size-len(locked), len(candidates))]
	}
	selected := slices.Clone(locked)
	seats := map[string]int{}
	if p.Genders != nil {
		seats["man"] = algorithm.GenderQuota(size, false)
		seats["woman"] = seats["man"]
		for _, id := range locked {
			seats[p.Genders[id]]--
		}
	}
	for _, id := range candidates {
		if len(selected) == size {
			break
		}
		if p.Genders != nil && seats[p.Genders[id]] <= 0 || !p.Compatible(id, selected, "") {
			continue
		}
		selected = append(selected, id)
		if p.Genders != nil {
			seats[p.Genders[id]]--
		}
	}
	return selected[len(locked):]
}

func fallbackGroups(p algorithm.StableGroupPlanner, users []string, ranges []algorithm.GroupRange) [][]string {
	sorted := slices.Clone(users)
	slices.SortFunc(sorted, algorithm.CompareIDs)
	minimum, maximum, n := 0, 0, 0
	for _, r := range ranges {
		if minimum+r.Min > len(users) {
			break
		}
		minimum += r.Min
		maximum += r.Max
		n++
	}
	remaining := sorted[:min(len(sorted), maximum)]
	result := make([][]string, 0, n)
	for _, r := range ranges[:n] {
		minimum -= r.Min
		size := min(r.Max, max(r.Min, len(remaining)-minimum))
		if size > len(remaining) {
			break
		}
		ids := fallbackMembers(p, remaining, nil, size)
		if len(ids) < r.Min || !p.Valid(ids) {
			break
		}
		result = append(result, ids)
		if len(p.Blocked) == 0 && p.Genders == nil && p.Met == nil {
			remaining = remaining[size:]
		} else {
			remaining = slices.DeleteFunc(remaining, func(id string) bool { return slices.Contains(ids, id) })
		}
	}
	return result
}

// GenerateTargets preserves existing assignments first. For tournament starts,
// verify full coverage before the scheduler changes any room membership.
func GenerateTargets(p algorithm.StableGroupPlanner, users []string, targets []GroupTarget, kinds map[string]string, exact bool) ([]GroupPlan, bool) {
	pool := map[string]bool{}
	remaining := []string{}
	for _, id := range users {
		if p.Weights[id] != nil && !pool[id] {
			pool[id] = true
			remaining = append(remaining, id)
		}
	}
	if len(targets) == 0 || len(pool) == 0 && !exact {
		return nil, true
	}
	anchored := map[string]bool{}
	for i, t := range targets {
		var ids []string
		for _, id := range t.Locked {
			if pool[id] && !anchored[id] {
				anchored[id] = true
				ids = append(ids, id)
			}
		}
		targets[i].Locked = ids
	}
	remaining = slices.DeleteFunc(remaining, func(id string) bool { return anchored[id] })
	assigned := map[string][]string{}
	empty := []GroupTarget{}
	ranges := []algorithm.GroupRange{}
	plans := []GroupPlan{}
	for _, t := range targets {
		count := len(t.Locked)
		if count > t.Range.Max || count > 0 && !p.ValidPairs(t.Locked) {
			continue
		}
		if count == 0 {
			empty = append(empty, t)
			ranges = append(ranges, t.Range)
			continue
		}
		ids := slices.Clone(t.Locked)
		valid := false
		for size := t.Range.Max; ; {
			if size > count {
				fill := p.PlanInviteBatch(remaining, t.Locked, size-count)
				ids = append(ids[:count], fill...)
			} else {
				ids = ids[:count]
			}
			valid = len(ids) >= t.Range.Min && p.Valid(ids)
			if valid || p.Genders == nil || len(ids) <= max(count, t.Range.Min) {
				break
			}
			// Retry a smaller even room without dropping locked members.
			size = len(ids) - 1
			size -= size % 2
		}
		if exact && !valid {
			sorted := slices.Clone(remaining)
			slices.SortFunc(sorted, algorithm.CompareIDs)
			fill := fallbackMembers(p, sorted, t.Locked, t.Range.Max)
			ids = append(ids[:count], fill...)
			valid = len(ids) >= t.Range.Min && p.Valid(ids)
		}
		if !valid {
			continue
		}
		used := map[string]bool{}
		for _, id := range ids[count:] {
			used[id] = true
		}
		remaining = slices.DeleteFunc(remaining, func(id string) bool { return used[id] })
		assigned[t.GroupID] = ids
		plans = append(plans, GroupPlan{t, ids})
	}
	if len(empty) > 0 {
		groups := p.PlanGroups(remaining, ranges, kinds)
		if exact && len(groups) != len(empty) {
			groups = fallbackGroups(p, remaining, ranges)
		}
		for i, ids := range groups {
			assigned[empty[i].GroupID] = ids
			plans = append(plans, GroupPlan{empty[i], ids})
		}
	}
	if !exact {
		return plans, true
	}
	return appendExactPlans(plans[:0], p, targets, assigned, pool)
}

// Check the final assignment in target order, consuming each eligible user once.
func appendExactPlans(plans []GroupPlan, p algorithm.StableGroupPlanner, targets []GroupTarget, assigned map[string][]string, pool map[string]bool) ([]GroupPlan, bool) {
	seen := map[string]bool{}
	for _, t := range targets {
		ids := assigned[t.GroupID]
		if !p.Valid(ids) || seen[t.GroupID] || len(ids) > 0 && (len(ids) < t.Range.Min || len(ids) > t.Range.Max) {
			return nil, false
		}
		seen[t.GroupID] = true
		for _, id := range ids {
			if !pool[id] {
				return nil, false
			}
			delete(pool, id)
		}
		plans = append(plans, GroupPlan{t, ids})
	}
	if len(pool) != 0 {
		return nil, false
	}
	return plans, true
}
