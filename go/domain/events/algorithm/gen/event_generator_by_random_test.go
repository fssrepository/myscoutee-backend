package gen

import (
	"slices"
	"testing"

	affinity "github.com/fssrepository/myscoutee-backend/go/domain/affinity/api"
	"github.com/fssrepository/myscoutee-backend/go/domain/events/algorithm"
)

func TestRandomRoomsRespectAffinityAndCapacity(t *testing.T) {
	planner := algorithm.NewPlanner(&affinity.GraphSnapshot{
		Users: []string{"a", "b", "c", "d", "isolated"},
		Edges: []affinity.Edge{
			{Left: "a", Right: "b", Weight: 1}, {Left: "b", Right: "c", Weight: 0.1}, {Left: "c", Right: "d", Weight: 0.9},
		},
	})
	for _, tc := range []struct {
		name          string
		users, locked []string
		want          [][]string
	}{
		{"below minimum", []string{"a"}, nil, nil},
		{"disconnected users", []string{"a", "isolated"}, nil, nil},
		{"one complete room", []string{"a", "b", "isolated"}, nil, [][]string{{"a", "b"}}},
		{"stronger ties first", []string{"d", "a", "b", "c", "a"}, nil, [][]string{{"a", "b"}, {"c", "d"}}},
		{"fill anchored room", []string{"a", "b", "c", "d"}, []string{"c", "absent"}, [][]string{{"c", "d"}, {"a", "b"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pair := algorithm.GroupRange{Min: 2, Max: 2}
			targets := []GroupTarget{{GroupID: "one", Range: pair, Locked: tc.locked}, {GroupID: "two", Range: pair}}
			plans, ok := GenerateTargets(planner, tc.users, targets, nil, false)
			if !ok || len(plans) != len(tc.want) {
				t.Fatalf("plans = %+v, ok = %v, want %v", plans, ok, tc.want)
			}
			for i, plan := range plans {
				if plan.Target.GroupID != targets[i].GroupID || !slices.Equal(plan.Members, tc.want[i]) {
					t.Errorf("plan %d = %+v, want %v", i, plan, tc.want[i])
				}
			}
		})
	}
}

func TestGroupConstraints(t *testing.T) {
    ids:=[]string{"a","b","c","d","e","f","g"}
    g:=&affinity.GraphSnapshot{Users:ids}
    for i,x:=range ids {for _,y:=range ids[:i]{g.Edges=append(g.Edges,affinity.Edge{Left:x,Right:y,Weight:1})}}
    for _,tc:=range []struct{name string; men int; strict, missing bool; count int; locked []string; want bool}{
        {"balanced",3,true,false,6,nil,true},{"men",4,true,false,6,nil,false},{"women",2,true,false,6,nil,false},
        {"flexible men",4,false,false,6,nil,true},{"flexible women",2,false,false,6,nil,true},
        {"another match",4,true,false,7,nil,true},{"unknown",3,true,true,6,nil,false},
        {"fixed",3,true,false,6,ids[:2],true},{"too many fixed",4,true,false,7,ids[:4],false},
    } {
        t.Run(tc.name,func(t *testing.T){
            p:=algorithm.NewPlanner(g)
            kinds:=map[string]string{}
            for i,id:=range ids {kinds[id]="woman";if i<tc.men{kinds[id]="man"}}
            if tc.missing {delete(kinds,"c")}
            if tc.strict {p.Genders=kinds}
            targets:=[]GroupTarget{{GroupID:"x",Range:algorithm.GroupRange{Min:6,Max:6},Locked:tc.locked}}
            plan,ok:=GenerateTargets(p,ids[:tc.count],targets,kinds,false)
            if !ok || (len(plan)==1)!=tc.want || len(plan)>0 && !p.Valid(plan[0].Members) {t.Fatalf("unexpected plan %v",plan)}
        })
    }
}

func TestGroupConstraintsFallback(t *testing.T) {
    g:=&affinity.GraphSnapshot{Users:[]string{"a","b","c","d"}}
    p:=algorithm.NewPlanner(g)
    blocks:=algorithm.Pairs{}
    blocks.Add("a","b")
    p.Restrict(blocks,nil)
    for _,locked:=range [][]string{nil,{"a"}} {
        r:=algorithm.GroupRange{Min:2,Max:2}
        targets:=[]GroupTarget{{GroupID:"x",Range:r,Locked:locked},{GroupID:"y",Range:r}}
        plans,ok:=GenerateTargets(p,g.Users,targets,nil,true)
        if !ok||len(plans)!=2||!slices.Equal(plans[0].Members,[]string{"a","c"}){t.Fatalf("fallback %+v",plans)}
        plans,ok=GenerateTargets(p,g.Users[:2],targets[:1],nil,true)
        if ok||len(plans)!=0 {t.Fatalf("impossible pair %+v",plans)}
    }
}
