const MONTHS = [
  "Jan",
  "Feb",
  "Mar",
  "Apr",
  "May",
  "Jun",
  "Jul",
  "Aug",
  "Sep",
  "Oct",
  "Nov",
  "Dec",
];

function twoDigits(value: number): string {
  return String(value).padStart(2, "0");
}

export function formatOffset(minutesEastOfUtc: number): string {
  const sign = minutesEastOfUtc < 0 ? "-" : "+";
  const minutes = Math.abs(minutesEastOfUtc);
  return `${sign}${twoDigits(Math.floor(minutes / 60))}:${twoDigits(minutes % 60)}`;
}

/** A day as `2 Nov 2026`, from its fields in the viewer's time zone. */
export function formatDay(time: Date): string {
  return `${time.getDate()} ${MONTHS[time.getMonth()]} ${time.getFullYear()}`;
}

/** How much of a time a screen shows. */
export interface TimeStyle {
  /** To the minute, for a row in a list, so its times read at a glance. */
  minute?: boolean;
  /**
   * Leaves out the date when the time falls on the viewer's current day, so
   * today's times lead with the clock. The caller must renew it at midnight,
   * or yesterday's times would read as today's.
   */
  now?: Date;
}

/**
 * An RFC 3339 time from the server as a screen shows it, in the viewer's time
 * zone: `2 Nov 2026, 09:14:55`. It leaves out the UTC offset, so in the hour
 * that repeats when the clocks go back, two times can read alike. Time.svelte
 * shows formatTime on hover, which tells them apart.
 */
export function formatLocalTime(
  rfc3339: string,
  { minute = false, now }: TimeStyle = {},
): string {
  const time = new Date(rfc3339);
  const parts = [time.getHours(), time.getMinutes()];
  if (!minute) parts.push(time.getSeconds());
  const clock = parts.map(twoDigits).join(":");
  const day = formatDay(time);
  return now !== undefined && formatDay(now) === day
    ? clock
    : `${day}, ${clock}`;
}

/**
 * The full time, with the UTC offset in force on its date, for the hover of a
 * shown time: `2 Nov 2026, 09:14:55 +01:00`.
 */
export function formatTime(rfc3339: string): string {
  const offset = -new Date(rfc3339).getTimezoneOffset();
  return `${formatLocalTime(rfc3339)} ${formatOffset(offset)}`;
}

/** Milliseconds from `now` to the viewer's next midnight. */
export function untilMidnight(now: Date): number {
  const midnight = new Date(now);
  midnight.setHours(24, 0, 0, 0);
  return midnight.getTime() - now.getTime();
}
