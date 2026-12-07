package diagnosis

import (
	"strings"
	"testing"
	"time"

	"github.com/cn8001/reforgepulse/internal/domain"
	"github.com/cn8001/reforgepulse/internal/platform"
)

func find(fs []domain.Finding, rule string) *domain.Finding {
	for i := range fs {
		if fs[i].Rule == rule {
			return &fs[i]
		}
	}
	return nil
}

func events(n int, detail string) []domain.CrashEvent {
	out := make([]domain.CrashEvent, n)
	for i := range out {
		out[i] = domain.CrashEvent{Time: time.Date(2026, 11, i+1, 12, 0, 0, 0, time.UTC), Detail: detail}
	}
	return out
}

func TestEvaluate_HealthyPCHasNoFindings(t *testing.T) {
	// Arrange
	in := Input{Overview: domain.Overview{Elevated: true, CPUModel: "AMD Ryzen 7 7800X3D"}}

	// Act
	got := Evaluate(in)

	// Assert
	if len(got) != 0 {
		t.Fatalf("findings = %+v", got)
	}
}

func TestEvaluate_RaptorLakeOldMicrocode(t *testing.T) {
	// Arrange
	in := Input{
		Overview: domain.Overview{Elevated: true, CPUModel: "Intel(R) Core(TM) i9-14900KS"},
		Crashes:  domain.CrashEvidence{Microcode: 0x129, WHEA: events(4, "APIC 20")},
	}

	// Act
	got := Evaluate(in)

	// Assert
	v := find(got, "intel-vmin")
	if v == nil || v.Action == nil || v.Action.Kind != "cpu-cap" {
		t.Fatalf("intel-vmin = %+v", v)
	}
	w := find(got, "whea")
	if w == nil || w.Confidence != domain.Likely || !strings.Contains(w.Summary, "APIC 20 ×4") {
		t.Fatalf("whea = %+v", w)
	}
}

func TestEvaluate_FixedMicrocodeAndLaptopsAreQuiet(t *testing.T) {
	for _, in := range []Input{
		{Overview: domain.Overview{Elevated: true, CPUModel: "Intel(R) Core(TM) i9-14900K"}, Crashes: domain.CrashEvidence{Microcode: 0x12F}},
		{Overview: domain.Overview{Elevated: true, CPUModel: "Intel(R) Core(TM) i7-13700HX"}, Crashes: domain.CrashEvidence{Microcode: 0x120}},
	} {
		// Act
		got := Evaluate(in)

		// Assert
		if find(got, "intel-vmin") != nil {
			t.Fatalf("flagged %s", in.Overview.CPUModel)
		}
	}
}

func TestEvaluate_SeesACPUFaultWithoutWHEA(t *testing.T) {
	// Arrange
	in := noWHEAPC()

	// Act
	got := Evaluate(in)

	// Assert
	f := find(got, "instruction-faults")
	if f == nil || f.Severity != domain.High || !strings.Contains(f.Summary, "page offset 0x979") || len(f.Evidence) != 6 {
		t.Fatalf("instruction-faults = %+v", f)
	}
	d := find(got, "intel-vmin-damage")
	if d == nil || d.Confidence != domain.Likely || d.Action == nil {
		t.Fatalf("intel-vmin-damage = %+v", d)
	}
	if b := find(got, "bugchecks"); b == nil || !strings.Contains(b.Title, "in 180 days") || !strings.Contains(b.Summary, "one unstable part") {
		t.Fatalf("bugchecks = %+v", b)
	}
	if find(got, "intel-vmin") != nil {
		t.Fatal("fixed microcode was flagged as needing the fix")
	}
}

func TestEvaluate_OneIllegalInstructionIsNotAPattern(t *testing.T) {
	// Arrange
	in := Input{Crashes: domain.CrashEvidence{Bugchecks: []domain.CrashEvent{
		{Detail: "0x3B", Params: []string{"0xC000001D", "0xFFFFF80531EAB979", "0x0", "0x0"}},
	}}}

	// Act
	got := Evaluate(in)

	// Assert
	if find(got, "instruction-faults") != nil {
		t.Fatal("a single illegal instruction became a finding")
	}
}

func TestEvaluate_SeverityOrderAndRestartWording(t *testing.T) {
	// Arrange
	in := Input{
		Overview: domain.Overview{Elevated: true},
		Crashes:  domain.CrashEvidence{Restarts: events(3, ""), DiskErrors: events(1, `\Device\Harddisk1\DR1`)},
		Live:     domain.Live{Memory: domain.Measurement{Status: domain.Measured, Value: 95}},
	}

	// Act
	got := Evaluate(in)

	// Assert
	if got[0].Rule != "disk-errors" || got[0].Severity != domain.Critical {
		t.Fatalf("first = %+v, want the critical disk finding", got[0])
	}
	r := find(got, "unexpected-restarts")
	if r == nil || r.Severity != domain.High || r.Alternatives == "" {
		t.Fatalf("restarts = %+v", r)
	}
	if find(got, "memory-pressure") == nil {
		t.Fatal("memory pressure at 95% was not reported")
	}
}

func TestEvaluate_AppCrashesNeedRepeats(t *testing.T) {
	// Arrange
	in := Input{Overview: domain.Overview{Elevated: true}, Crashes: domain.CrashEvidence{
		AppCrashes: append(events(3, "game.exe in d3d12.dll"), events(1, "once.exe")...),
	}}

	// Act
	got := Evaluate(in)

	// Assert
	if len(got) != 1 || !strings.Contains(got[0].Title, "game.exe") {
		t.Fatalf("findings = %+v", got)
	}
}

func TestEvaluate_ManyCrashingAppsOnUnstablePC(t *testing.T) {
	// Arrange
	var crashes []domain.CrashEvent
	for _, app := range []string{"a.exe", "b.exe", "c.exe", "d.exe", "e.exe"} {
		crashes = append(crashes, events(2, app+" in x.dll")...)
	}
	in := Input{Overview: domain.Overview{Elevated: true},
		Crashes: domain.CrashEvidence{AppCrashes: crashes, WHEA: append(events(2, "APIC 32"), events(1, "APIC 33")...)}}

	// Act
	got := Evaluate(in)

	// Assert
	f := find(got, "system-instability")
	if f == nil || find(got, "app-crash") != nil {
		t.Fatalf("findings = %+v", got)
	}
	w := find(got, "whea")
	if !strings.Contains(w.Summary, "APIC 32 and 33 are likely two threads of one core") {
		t.Fatalf("whea = %s", w.Summary)
	}
}

func TestEvaluate_MissingDriversButNotDisabledDevices(t *testing.T) {
	// Arrange
	in := Input{Overview: domain.Overview{Elevated: true}, Devices: []platform.ProblemDevice{
		{Name: "PCI Device", ErrorCode: 28},
		{Name: "Turned off on purpose", ErrorCode: 22},
	}}

	// Act
	f := find(Evaluate(in), "problem-devices")

	// Assert
	if f == nil || f.Severity != domain.Medium || len(f.Evidence) != 1 || !strings.Contains(f.Evidence[0], "no driver installed") {
		t.Fatalf("finding = %+v", f)
	}
}

func TestEvaluate_KeysNameTheSubjectAndLatestIsItsNewestEvent(t *testing.T) {
	// Arrange
	game := events(3, "game.exe in d3d12.dll")
	other := events(4, "other.exe in x.dll")
	in := Input{Overview: domain.Overview{Elevated: true}, Crashes: domain.CrashEvidence{
		AppCrashes: append(game, other...), Restarts: events(2, ""),
	}}

	// Act
	got := Evaluate(in)

	// Assert
	keys := map[string]domain.Finding{}
	for _, f := range got {
		keys[f.Key] = f
	}
	g, ok := keys["app-crash:game.exe in d3d12.dll"]
	if !ok || !g.Latest.Equal(game[2].Time) {
		t.Fatalf("game finding = %+v, keys %v", g, keys)
	}
	r, ok := keys["unexpected-restarts"]
	if !ok || !r.Latest.Equal(time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("restarts = %+v", r)
	}
}
