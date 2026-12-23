package size

import "testing"

func TestLearn(t *testing.T) {
	if e := Learn(nil, nil); e != First {
		t.Errorf("nothing known: %+v", e)
	}
	e := Learn([]Sample{{CPUs: 1, Mem: 1 << 30}, {CPUs: 5, Mem: 512 << 20}}, []Sample{{CPUs: 50, Mem: 50 << 30}})
	if e.CPUs != 6 || e.Mem != 1280<<20 { // 1.2G, up to the next 64M
		t.Errorf("own runs: %+v", e)
	}
	if e := Learn(nil, []Sample{{CPUs: 0.5, Mem: 10 << 30}}); e.CPUs != First.CPUs || e.Mem != 12<<30 {
		t.Errorf("others: %+v", e)
	}
	if e := Learn([]Sample{{}}, nil); e.CPUs != minCPUs || e.Mem != minMem {
		t.Errorf("nothing measured: %+v", e)
	}
}
