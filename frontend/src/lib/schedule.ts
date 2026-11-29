// Scheduled send (D-13). The backend reads the time in Europe/Istanbul. The frontend does no zone math
// beyond showing that zone, so the marketer sees the same clock in the input and on the dashboard.
const ZONE = 'Europe/Istanbul'

export const SCHEDULE_ZONE_LABEL = 'İstanbul saati (UTC+3)'

// istanbulInputNow returns the current Istanbul time in the format of a datetime-local input.
export function istanbulInputNow(at: Date = new Date()): string {
  const parts = new Intl.DateTimeFormat('en-CA', {
    timeZone: ZONE, hourCycle: 'h23',
    year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit',
  }).formatToParts(at)
  const p = Object.fromEntries(parts.map((x) => [x.type, x.value]))
  return `${p.year}-${p.month}-${p.day}T${p.hour}:${p.minute}`
}

// formatIstanbul shows an instant (RFC 3339) as an Istanbul date and time.
export function formatIstanbul(iso: string): string {
  return new Intl.DateTimeFormat('tr-TR', { timeZone: ZONE, dateStyle: 'long', timeStyle: 'short' }).format(new Date(iso))
}
