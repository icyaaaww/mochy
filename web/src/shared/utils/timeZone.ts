/** The IANA name of a time zone as this browser reads it: its case set right (asia/shanghai
 * is Asia/Shanghai) and, where the engine canonicalises, an alias read as its zone; '' for a
 * name the browser does not know. */
export function canonicalTimeZone(zone: string): string {
  if (!zone) return ''
  try {
    return new Intl.DateTimeFormat('en-US', { timeZone: zone }).resolvedOptions().timeZone
  } catch {
    return ''
  }
}

/** The IANA name of the browser's time zone, '' when the platform does not report one. */
export function browserTimeZone(): string {
  return Intl.DateTimeFormat().resolvedOptions().timeZone ?? ''
}
