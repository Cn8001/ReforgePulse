// Package crashes collects what Windows recorded about crashes and hardware
// errors, the same evidence crash-diag.ps1 gathered by hand.
package crashes

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cn8001/reforgepulse/internal/domain"
	"github.com/cn8001/reforgepulse/internal/platform"
)

// DefaultDays is how far back a scan reads when nobody chose. A PC switched
// off for weeks needs longer: its crashes are older than that.
const (
	DefaultDays = 30
	MaxDays     = 365
	maxEvent    = 1000 // per source, so a year of corrected WHEA errors cannot crowd a scan out
)

// tuning matches drivers of overclocking, monitoring and RGB tools that
// write to the CPU or the board directly; crash dumps often show them loaded.
var tuning = regexp.MustCompile(`(?i)iocbios|ntiolib|winring0|rtcore|xtu|throttle|asio|glckio|eneio|magdrv|inpoutx|cpuz|hwinfo`)

type Inspector struct {
	m   platform.Machine
	now func() time.Time
}

func New(m platform.Machine) *Inspector { return &Inspector{m: m, now: time.Now} }

// Collect reads the last days days, DefaultDays when days is 0. A source
// that fails is left empty and the first such error is kept, so the rest
// still counts.
func (in *Inspector) Collect(ctx context.Context, days int) (domain.CrashEvidence, error) {
	if days == 0 {
		days = DefaultDays
	}
	if days < 1 || days > MaxDays {
		return domain.CrashEvidence{}, fmt.Errorf("%d days is outside 1 to %d", days, MaxDays)
	}
	since := in.now().AddDate(0, 0, -days)
	ev := domain.CrashEvidence{Since: since, Days: days}
	var errs []error
	read := func(provider string, ids []uint32, detail func(platform.Event) string) []domain.CrashEvent {
		return in.read(ctx, "System", provider, ids, since, detail, &errs)
	}
	readApp := func(provider string, ids []uint32, detail func(platform.Event) string) []domain.CrashEvent {
		return in.read(ctx, "Application", provider, ids, since, detail, &errs)
	}
	ev.Bugchecks = in.events(ctx, "System", "Microsoft-Windows-WER-SystemErrorReporting", []uint32{1001}, since, func(e platform.Event) domain.CrashEvent {
		code, rest, _ := strings.Cut(e.Data["param1"], " ")
		return domain.CrashEvent{Time: e.Time, ID: e.ID, Detail: hexCode(code, 16), Params: bugcheckParams(rest)}
	}, &errs)
	ev.Restarts = read("Microsoft-Windows-Kernel-Power", []uint32{41}, func(e platform.Event) string {
		if b := e.Data["PowerButtonTimestamp"]; b != "" && b != "0" {
			return "power button" // someone held it down, so the restart says nothing about the PC
		}
		return hexCode(e.Data["BugcheckCode"], 10)
	})
	ev.Throttling = read("Microsoft-Windows-Kernel-Processor-Power", []uint32{37}, func(e platform.Event) string {
		return "processor " + e.Data["Number"]
	})
	ev.DriverInstalls = read("Microsoft-Windows-UserPnp", []uint32{20001}, func(e platform.Event) string {
		return strings.TrimSpace(e.Data["DriverProvider"] + " " + e.Data["DriverName"] + " " + e.Data["DriverVersion"])
	})
	ev.Updates = read("Microsoft-Windows-WindowsUpdateClient", []uint32{19}, func(e platform.Event) string {
		return field(e, "updateTitle", "param1")
	})
	// Windows 10 and 11 log 1101 to 1103, older ones 1201 and 1202. A test
	// cancelled halfway (1103) proves nothing either way.
	ev.MemoryTests = read("Microsoft-Windows-MemoryDiagnostics-Results", []uint32{1101, 1102, 1103, 1201, 1202}, func(e platform.Event) string {
		switch e.ID {
		case 1102, 1202:
			return "errors found"
		case 1103:
			return "cancelled"
		}
		return "no errors"
	})
	ev.WHEA = read("Microsoft-Windows-WHEA-Logger", nil, func(e platform.Event) string {
		if a, ok := e.Data["ApicId"]; ok {
			return "APIC " + a
		}
		return e.Data["PrimaryDeviceName"]
	})
	ev.GPUResets = read("Display", []uint32{4101}, func(e platform.Event) string { return e.Data["param1"] })
	ev.DiskErrors = append(read("disk", []uint32{7, 51, 153}, device), read("Microsoft-Windows-Ntfs", []uint32{55}, device)...)
	ev.Services = read("Service Control Manager", []uint32{7000, 7009, 7031, 7034}, func(e platform.Event) string {
		if e.ID == 7009 {
			return e.Data["param2"] // 7009 puts the timeout first and the service second
		}
		return e.Data["param1"]
	})
	ev.AppCrashes = append(readApp("Application Error", []uint32{1000}, func(e platform.Event) string {
		app, mod := field(e, "AppName", "param1"), field(e, "ModuleName", "param4")
		if mod != "" && !strings.EqualFold(mod, app) {
			return app + " in " + mod
		}
		return app
	}), readApp(".NET Runtime", []uint32{1026}, func(e platform.Event) string { return ".NET app" })...)
	ev.AppHangs = readApp("Application Hang", []uint32{1002}, func(e platform.Event) string { return field(e, "AppName", "param1") })
	if err := ctx.Err(); err != nil {
		return domain.CrashEvidence{}, err
	}
	if len(errs) > 0 {
		ev.EventsError = errs[0].Error()
	}

	ev.Minidumps = minidumps(in.m.DumpDir())
	ev.Microcode, _ = in.m.Microcode(ctx)
	if svcs, err := in.m.Services(ctx); err == nil {
		for _, s := range svcs {
			if s.Start != 4 && (tuning.MatchString(s.Name) || tuning.MatchString(s.ImagePath)) {
				ev.Tuning = append(ev.Tuning, s.Name)
			}
		}
	}
	return ev, nil
}

func (in *Inspector) read(ctx context.Context, channel, provider string, ids []uint32, since time.Time,
	detail func(platform.Event) string, errs *[]error) []domain.CrashEvent {
	return in.events(ctx, channel, provider, ids, since, func(e platform.Event) domain.CrashEvent {
		return domain.CrashEvent{Time: e.Time, ID: e.ID, Detail: detail(e)}
	}, errs)
}

func (in *Inspector) events(ctx context.Context, channel, provider string, ids []uint32, since time.Time,
	reduce func(platform.Event) domain.CrashEvent, errs *[]error) []domain.CrashEvent {
	events, err := in.m.Events(ctx, channel, provider, ids, since, maxEvent)
	if err != nil {
		*errs = append(*errs, err)
	}
	out := make([]domain.CrashEvent, 0, len(events))
	for _, e := range events {
		out = append(out, reduce(e))
	}
	return out
}

// bugcheckParams reads "(0x00000000c000001d, 0xfffff8050d93b979, ...)", the
// part of WER 1001's param1 after the code, into normalised hex.
func bugcheckParams(s string) []string {
	s = strings.Trim(strings.TrimSpace(s), "()")
	if s == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(s, ",") {
		n, err := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(p)), "0x"), 16, 64)
		if err != nil {
			return nil // a half-read list would shift every parameter's meaning
		}
		out = append(out, fmt.Sprintf("0x%X", n))
	}
	return out
}

// field reads EventData by name, falling back to its position: older event
// manifests leave the fields unnamed.
func field(e platform.Event, name, position string) string {
	if v := e.Data[name]; v != "" {
		return v
	}
	return e.Data[position]
}

func device(e platform.Event) string { return field(e, "DeviceName", "param1") }

// hexCode turns "0x0000003b" or "59" into "0x3B"; zero and junk become "".
func hexCode(s string, base int) string {
	s = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(s)), "0x")
	n, err := strconv.ParseUint(s, base, 64)
	if err != nil || n == 0 {
		return ""
	}
	return fmt.Sprintf("0x%X", n)
}

func minidumps(dir string) []string {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) || err != nil {
		return nil
	}
	type dump struct {
		name string
		at   time.Time
	}
	var ds []dump
	for _, e := range entries {
		if info, err := e.Info(); err == nil && !e.IsDir() {
			ds = append(ds, dump{e.Name(), info.ModTime()})
		}
	}
	sort.Slice(ds, func(i, j int) bool { return ds[i].at.After(ds[j].at) })
	out := make([]string, len(ds))
	for i, d := range ds {
		out[i] = fmt.Sprintf("%s (%s)", d.name, d.at.Format("2006-01-02 15:04"))
	}
	return out
}
