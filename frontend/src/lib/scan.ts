import { ref, watch } from 'vue'
import { DeleteFinding, Last, Reopen, Report, Reports, Resolve, Scan } from '../../bindings/github.com/cn8001/reforgepulse/internal/app/scanservice'
import type { Finding, ReportSummary, ScanResult } from '../../bindings/github.com/cn8001/reforgepulse/internal/domain/models'

// One scan state for Home and Issues, so both show the same result. An older
// report opened on Issues goes in viewed, so Home keeps the latest.
export const scan = ref<ScanResult | null>(null)
export const viewed = ref<ScanResult | null>(null)
export const reports = ref<ReportSummary[]>([])
export const scanning = ref(false)
export const scanError = ref('')

// How far back a scan reads. 30 days misses a PC that was switched off for
// weeks, so the choice is kept between runs.
export const dayChoices = [30, 90, 180, 365] as const
const savedDays = Number(localStorage.getItem('scan.days'))
export const scanDays = ref<number>(dayChoices.includes(savedDays as (typeof dayChoices)[number]) ? savedDays : 30)
watch(scanDays, (d) => localStorage.setItem('scan.days', String(d)))

// The span a saved scan read; scans from before the choice existed read 30.
export const daysOf = (r: ScanResult | null | undefined) => r?.days || 30

export async function runScan() {
  if (scanning.value) return
  scanning.value = true
  scanError.value = ''
  try {
    scan.value = await Scan(scanDays.value)
    viewed.value = null
    await loadReports()
  } catch (e) {
    scanError.value = String(e)
  } finally {
    scanning.value = false
  }
}

// A failed read keeps what is shown; null means no report is left.
export async function loadLastScan() {
  scan.value = await Last().catch(() => scan.value)
}

export async function loadReports() {
  reports.value = (await Reports().catch(() => null)) ?? reports.value
}

export async function openReport(id: string) {
  viewed.value = id === scan.value?.id ? null : await Report(id)
}

// Still needing attention: open, or resolved and then seen again.
export const active = (f: Finding) => f.status !== 'resolved'

// Deleting a finding changes one saved scan; the shown ones are reread.
export async function deleteFinding(reportId: string, f: Finding) {
  await DeleteFinding(reportId, f.key)
  const id = viewed.value?.id
  await Promise.all([loadLastScan(), loadReports(), id ? Report(id).then((r) => (viewed.value = r)) : null])
}

// Resolve and Reopen change every report's statuses, so all are reread.
export async function setResolved(f: Finding, resolved: boolean) {
  await (resolved ? Resolve(f.key, f.title) : Reopen(f.key))
  const id = viewed.value?.id
  await Promise.all([loadLastScan(), loadReports(), id ? Report(id).then((r) => (viewed.value = r)) : null])
}

// Every finding is read from Windows' own records and can be wrong; the user
// decides what to do with it. Shown under each finding and under the list.
export const estimate =
  'These are estimates drawn from what Windows recorded, not a diagnosis. Do not rely on them alone; what you do with them is your decision and your responsibility.'

// Red and amber are spent only on what needs attention; the signal colour
// stays for live data, so low and info findings are grey.
export const severityTone: Record<string, string> = {
  critical: 'var(--bad)',
  high: 'var(--bad)',
  medium: 'var(--warn)',
  low: 'var(--muted)',
  info: 'var(--muted)',
}
