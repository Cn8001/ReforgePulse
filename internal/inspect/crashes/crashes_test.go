package crashes

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cn8001/reforgepulse/internal/platform"
)

type fakeMachine struct {
	platform.Machine
	events map[string][]platform.Event
	failOn string
	dumps  string
}

func (f fakeMachine) Events(_ context.Context, _, provider string, _ []uint32, _ time.Time, _ int) ([]platform.Event, error) {
	if provider == f.failOn {
		return nil, errors.New("access denied")
	}
	return f.events[provider], nil
}
func (f fakeMachine) Microcode(context.Context) (uint32, error) { return 0x129, nil }
func (f fakeMachine) Services(context.Context) ([]platform.Service, error) {
	return []platform.Service{{Name: "XtuComponent", Start: 3}, {Name: "WinRing0", Start: 4}, {Name: "Beep", Start: 1}}, nil
}
func (f fakeMachine) DumpDir() string { return f.dumps }

func TestInspector_CollectsAndNormalises(t *testing.T) {
	// Arrange
	dumps := t.TempDir()
	_ = os.WriteFile(filepath.Join(dumps, "111626-1.dmp"), nil, 0o644)
	m := fakeMachine{dumps: dumps, failOn: "Display", events: map[string][]platform.Event{
		"Microsoft-Windows-WER-SystemErrorReporting": {{ID: 1001, Data: map[string]string{"param1": "0x0000003b (0x00000000c000001d, 0xfffff8050d93b979, 0xfffffa0fae56e5e0, 0x0000000000000000)"}}},
		"Microsoft-Windows-Kernel-Power":             {{ID: 41, Data: map[string]string{"BugcheckCode": "59"}}, {ID: 41, Data: map[string]string{"BugcheckCode": "0"}}},
		"Microsoft-Windows-WHEA-Logger":              {{ID: 19, Data: map[string]string{"ApicId": "20"}}},
	}}
	in := New(m)

	// Act
	ev, err := in.Collect(context.Background(), 0)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if ev.Bugchecks[0].Detail != "0x3B" || ev.Restarts[0].Detail != "0x3B" || ev.Restarts[1].Detail != "" {
		t.Fatalf("codes = %+v / %+v", ev.Bugchecks, ev.Restarts)
	}
	if p := ev.Bugchecks[0].Params; len(p) != 4 || p[0] != "0xC000001D" || p[1] != "0xFFFFF8050D93B979" || p[3] != "0x0" {
		t.Fatalf("params = %v", p)
	}
	if ev.Days != DefaultDays {
		t.Fatalf("days = %d, want the default %d", ev.Days, DefaultDays)
	}
	if ev.WHEA[0].Detail != "APIC 20" || ev.Microcode != 0x129 || len(ev.Minidumps) != 1 {
		t.Fatalf("evidence = %+v", ev)
	}
	if len(ev.Tuning) != 1 || ev.Tuning[0] != "XtuComponent" {
		t.Fatalf("tuning = %v, want only the enabled XTU driver", ev.Tuning)
	}
	if ev.EventsError == "" {
		t.Fatal("a failed source was not reported")
	}
}

type sinceMachine struct {
	fakeMachine
	since *time.Time
}

func (s sinceMachine) Events(_ context.Context, _, _ string, _ []uint32, since time.Time, _ int) ([]platform.Event, error) {
	*s.since = since
	return nil, nil
}

func TestInspector_ReadsTheChosenWindow(t *testing.T) {
	// Arrange
	var since time.Time
	in := New(sinceMachine{fakeMachine{dumps: t.TempDir()}, &since})
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	in.now = func() time.Time { return now }

	// Act
	ev, err := in.Collect(context.Background(), 180)
	_, tooLong := in.Collect(context.Background(), MaxDays+1)

	// Assert
	if err != nil || ev.Days != 180 || !since.Equal(now.AddDate(0, 0, -180)) {
		t.Fatalf("days = %d, since = %v, err = %v", ev.Days, since, err)
	}
	if tooLong == nil {
		t.Fatal("a window past the maximum was accepted")
	}
}

func TestBugcheckParams_RejectsAHalfReadList(t *testing.T) {
	// Act
	got := bugcheckParams("(0x1, junk, 0x3)")

	// Assert
	if got != nil {
		t.Fatalf("params = %v, want none", got)
	}
}
