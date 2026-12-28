package route

import (
	"fmt"
	"strings"
	"testing"
)

func TestHotspotRanges(t *testing.T) {
	var logs []string
	s := solver{p: &Problem{NX: 16, NY: 1, Rules: Rules{Grid: 2.5}, Nets: []NetIn{{Name: "A"}}},
		nets: []netState{{cells: []int32{0, 1, 2, 8, 9}, lays: make([]int8, 5), vias: []int32{6}}},
		o:    Options{Log: func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }}}
	s.po[0] = make([]int16, 16)
	s.po[0][2] = 1
	s.to[0] = []uint16{2, 2, 2, 0, 0, 0, 0, 0, 2, 1}
	s.vo = []uint16{0, 0, 0, 0, 0, 0, 2}
	s.logHotspots()
	if len(logs) != 3 || !strings.Contains(logs[0], "(0,0)-(2.5,0)") || !strings.Contains(logs[1], "(20,0)-(20,0)") || !strings.Contains(logs[2], "via at (15,0)") {
		t.Fatal(logs)
	}
}
