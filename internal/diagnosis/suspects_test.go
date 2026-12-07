package diagnosis

import (
	"strings"
	"testing"
	"time"

	"github.com/cn8001/reforgepulse/internal/domain"
	"github.com/cn8001/reforgepulse/internal/platform"
)

func suspect(ss []domain.Suspect, area string) domain.Suspect {
	for _, s := range ss {
		if s.Area == area {
			return s
		}
	}
	return domain.Suspect{}
}

func TestSuspects_QuietPCHasNone(t *testing.T) {
	// Act
	got := Suspects(Input{})

	// Assert
	if got != nil {
		t.Fatalf("suspects = %+v", got)
	}
}

func TestSuspects_WeighsEveryAreaNotJustCPU(t *testing.T) {
	// Arrange: a PC like the one this was built on.
	day := func(d int) time.Time { return time.Date(2026, 11, d, 12, 0, 0, 0, time.UTC) }
	in := Input{
		Overview: domain.Overview{CPUModel: "Intel(R) Core(TM) i9-14900KS"},
		Hardware: platform.HardwareFacts{
			Hypervisor: true,
			Memory: []platform.MemoryModule{
				{Slot: "A1", Part: "F5-6400", RatedMHz: 4000, ConfiguredMHz: 4000}, {Slot: "A2", Part: "F5-6400", RatedMHz: 4000, ConfiguredMHz: 4000},
				{Slot: "B1", Part: "F5-6400", RatedMHz: 4000, ConfiguredMHz: 4000}, {Slot: "B2", Part: "F5-6400", RatedMHz: 4000, ConfiguredMHz: 4000},
			},
			Disks: []platform.DiskHealth{{Name: "990 PRO", Health: "Healthy", TempC: -1, Wear: -1}},
		},
		Crashes: domain.CrashEvidence{
			Microcode:      0x133,
			WHEA:           []domain.CrashEvent{{Detail: "APIC 32"}, {Detail: "APIC 32"}, {Detail: "APIC 33"}},
			Bugchecks:      []domain.CrashEvent{{Time: day(10), Detail: "0x3B"}, {Time: day(11), Detail: "0x20001"}, {Time: day(12), Detail: "0x50"}},
			Restarts:       []domain.CrashEvent{{Time: day(10)}, {Time: day(11), Detail: "power button"}},
			Tuning:         []string{"XTUComponent"},
			DriverInstalls: []domain.CrashEvent{{Time: day(9), Detail: "NVIDIA nvlddmkm 32.0"}},
		},
	}

	// Act
	got := Suspects(in)

	// Assert
	if len(got) != 7 {
		t.Fatalf("got %d areas, want all 7", len(got))
	}
	if s := suspect(got, "cpu"); s.Verdict != strong || !strings.Contains(strings.Join(s.For, " "), "still crashing on microcode 0x133") {
		t.Fatalf("cpu = %+v", s)
	}
	if s := suspect(got, "memory"); s.Verdict != some || !strings.Contains(strings.Join(s.For, " "), "two per channel") {
		t.Fatalf("memory = %+v", s)
	}
	if s := suspect(got, "storage"); s.Verdict != none {
		t.Fatalf("storage = %+v", s)
	}
	if s := suspect(got, "heat"); s.Verdict != unmeasured {
		t.Fatalf("heat = %+v, want unmeasured, never clean", s)
	}
	if s := suspect(got, "power"); s.Verdict != some || !strings.Contains(strings.Join(s.Against, " "), "power button") {
		t.Fatalf("power = %+v", s)
	}
	if s := suspect(got, "drivers"); !strings.Contains(strings.Join(s.For, " "), "nvlddmkm") {
		t.Fatalf("drivers = %+v", s)
	}
	if s := suspect(got, "software"); s.Verdict != strong {
		t.Fatalf("software = %+v, want strong (tuning tools and hypervisor errors)", s)
	}
}

// noWHEAPC is a 14900KS on fixed microcode that crashed for three months
// without a single WHEA record, from its real event log.
func noWHEAPC() Input {
	bc := func(code string, params ...string) domain.CrashEvent {
		return domain.CrashEvent{Time: time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC), Detail: code, Params: params}
	}
	illegal := func(addr string) domain.CrashEvent {
		return bc("0x3B", "0xC000001D", addr, "0xFFFFA8039CBF4650", "0x0")
	}
	return Input{
		Overview: domain.Overview{CPUModel: "Intel(R) Core(TM) i9-14900KS"},
		Hardware: platform.HardwareFacts{Hypervisor: true, Disks: []platform.DiskHealth{{Name: "NVMe", Health: "Healthy", TempC: -1, Wear: -1}}},
		Crashes: domain.CrashEvidence{Days: 180, Microcode: 0x12F, Bugchecks: []domain.CrashEvent{
			bc("0x20001", "0x11", "0x78B37600000", "0x1005", "0xFFFFE70000805090"),
			illegal("0xFFFFF80531EAB979"), illegal("0xFFFFF8065DFAB979"), illegal("0xFFFFF80782CAB979"),
			illegal("0xFFFFF8067E1FB979"), illegal("0xFFFFF8006704B979"), illegal("0xFFFFF8050D93B979"),
			bc("0x3B", "0xC0000005", "0xFFFFF80079D10AEC", "0xFFFFFB094FC7E6C0", "0x0"),
			bc("0x1AA", "0xFFFFE58C66D91CE2", "0x2", "0xFFFFE58C66D912B0", "0xFFFFE58C66D91AA8"),
			bc("0x50", "0xFFFF9C8576E0B8D0", "0x0", "0xFFFFF800D980534E", "0x2"),
			bc("0x1A", "0x404", "0xFFFFCE0103F60CD0", "0x43AFBA1", "0x0"),
			bc("0xA", "0xFFFFF97FFFCBC020", "0x2", "0x0", "0xFFFFF803CAD34820"),
			bc("0x1E", "0xFFFFFFFFC0000005", "0xFFFFF80193FDC330", "0x0", "0xFFFFFFFFFFFFFFFF"),
			bc("0x3D", "0xFFFF80809CCE41E8", "0xFFFF80809CCE39F0", "0x0", "0x0"),
		}},
	}
}

func TestSuspects_CPUIsStrongWithoutAnyWHEA(t *testing.T) {
	// Arrange
	in := noWHEAPC()

	// Act
	got := Suspects(in)

	// Assert
	cpu := suspect(got, "cpu")
	if cpu.Verdict != strong {
		t.Fatalf("cpu = %+v, want strong from the blue screens alone", cpu)
	}
	for _, want := range []string{"0xC000001D", "page offset 0x979", "different stop codes", "still crashing on microcode 0x12F"} {
		if !strings.Contains(strings.Join(cpu.For, " "), want) {
			t.Fatalf("cpu.For lacks %q: %v", want, cpu.For)
		}
	}
	if mem := suspect(got, "memory"); !strings.Contains(strings.Join(mem.Against, " "), "random places") {
		t.Fatalf("memory = %+v, want the repeated instruction counted against it", mem)
	}
	if st := suspect(got, "storage"); st.Verdict != none {
		t.Fatalf("storage = %+v", st)
	}
	if drv := suspect(got, "drivers"); drv.Verdict == strong {
		t.Fatalf("drivers = %+v, the illegal-instruction spot is not a driver's", drv)
	}
}

func TestSuspects_RepeatedAccessViolationPointsAtADriver(t *testing.T) {
	// Arrange: one driver crashing at the same instruction, the address
	// moving with each boot.
	var bcs []domain.CrashEvent
	for _, a := range []string{"0xFFFFF80012340ABC", "0xFFFFF80056780ABC", "0xFFFFF8009ABC0ABC"} {
		bcs = append(bcs, domain.CrashEvent{Detail: "0x3B", Params: []string{"0xC0000005", a, "0x0", "0x0"}})
	}
	in := Input{Crashes: domain.CrashEvidence{Bugchecks: bcs}}

	// Act
	got := Suspects(in)

	// Assert
	if drv := suspect(got, "drivers"); !strings.Contains(strings.Join(drv.For, " "), "page offset 0xABC") {
		t.Fatalf("drivers = %+v", drv)
	}
	if cpu := suspect(got, "cpu"); cpu.Verdict == strong {
		t.Fatalf("cpu = %+v, an access violation at one spot is not a processor fault", cpu)
	}
}

func TestSuspects_IllegalInstructionsDoNotMakeOneCodeADriver(t *testing.T) {
	// Arrange: mostly 0x3B, but every one of them the processor's.
	var bcs []domain.CrashEvent
	for _, a := range []string{"0xFFFFF8051B33273E", "0xFFFFF8056C20273E", "0xFFFFF8001234573E", "0xFFFFF8009876573E"} {
		bcs = append(bcs, domain.CrashEvent{Detail: "0x3B", Params: []string{"0xC000001D", a, "0x0", "0x0"}})
	}
	bcs = append(bcs, domain.CrashEvent{Detail: "0x50"})
	in := Input{Crashes: domain.CrashEvidence{Bugchecks: bcs}}

	// Act
	got := Suspects(in)

	// Assert
	if drv := suspect(got, "drivers"); strings.Contains(strings.Join(drv.For, " "), "a code drivers usually raise") {
		t.Fatalf("drivers = %+v", drv)
	}
}

func TestSuspects_SavedTestsAreDecisive(t *testing.T) {
	// Arrange
	in := Input{
		Crashes: domain.CrashEvidence{Restarts: []domain.CrashEvent{{}}},
		Checks: []domain.CheckResult{
			{Name: "ramtest", At: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), ExitCode: 0},
			{Name: "ramtest", At: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC), ExitCode: 1},
			{Name: "coretest", At: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC), ExitCode: 0},
		},
	}

	// Act
	got := Suspects(in)

	// Assert
	if mem := suspect(got, "memory"); mem.Verdict != strong {
		t.Fatalf("memory = %+v, the newest memory test failed", mem)
	}
	if cpu := suspect(got, "cpu"); !strings.Contains(strings.Join(cpu.Against, " "), "core test passed") {
		t.Fatalf("cpu = %+v", cpu)
	}
}

func TestSuspects_MisjudgedMemoryWordsPointAtTheProcessor(t *testing.T) {
	// Arrange
	in := Input{
		Crashes: domain.CrashEvidence{Restarts: []domain.CrashEvent{{}}},
		Checks: []domain.CheckResult{
			{Name: "ramtest", At: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC), ExitCode: domain.MemoryTransient},
		},
	}

	// Act
	got := Suspects(in)

	// Assert
	if mem := suspect(got, "memory"); mem.Verdict == strong || !strings.Contains(strings.Join(mem.Against, " "), "right on a second look") {
		t.Fatalf("memory = %+v, values right on a second look are not the RAM's fault", mem)
	}
	if cpu := suspect(got, "cpu"); cpu.Verdict != strong || !strings.Contains(strings.Join(cpu.For, " "), "a core misjudged") {
		t.Fatalf("cpu = %+v", cpu)
	}
}

func TestSuspects_HotSensorIsEvidence(t *testing.T) {
	// Arrange
	in := Input{
		Crashes: domain.CrashEvidence{Restarts: []domain.CrashEvent{{}}},
		Sensors: platform.SensorStatus{Sensors: []platform.Sensor{
			{Source: "hwinfo", Group: "CPU [#0]", Name: "Core Max", Kind: "temp", Value: 70, Max: 100, Unit: "°C"},
		}},
	}

	// Act
	s := suspect(Suspects(in), "heat")

	// Assert
	if s.Verdict != strong || !strings.Contains(strings.Join(s.For, " "), "reached 100") {
		t.Fatalf("heat = %+v", s)
	}
}

func TestSuspects_CoolSensorsRuleHeatOut(t *testing.T) {
	// Arrange
	in := Input{
		Crashes: domain.CrashEvidence{Restarts: []domain.CrashEvent{{}}},
		Sensors: platform.SensorStatus{Sensors: []platform.Sensor{{Source: "nvml", Kind: "temp", Value: 40, Unit: "°C"}}},
	}

	// Act
	s := suspect(Suspects(in), "heat")

	// Assert
	if s.Verdict != none {
		t.Fatalf("heat = %+v", s)
	}
}

func TestSuspects_CancelledMemoryTestIsNotAPass(t *testing.T) {
	// Arrange
	in := Input{Overview: domain.Overview{Elevated: true}, Crashes: domain.CrashEvidence{
		Bugchecks:   []domain.CrashEvent{{Detail: "0x1A"}},
		MemoryTests: []domain.CrashEvent{{Detail: "cancelled"}},
	}}

	// Act
	got := Suspects(in)

	// Assert
	for _, s := range got {
		for _, a := range s.Against {
			if strings.Contains(a, "Memory Diagnostic passed") {
				t.Fatalf("a cancelled test counted as a pass: %+v", s)
			}
		}
	}
}
