import type { Email } from '@/types'

/** Extracts 4–8 digit OTP / verification codes when present in verification-like emails. */
export function extractOTPCode(email: Pick<Email, 'subject' | 'bodyText'> | null | undefined): string | null {
  if (!email) return null
  const haystack = `${email.subject ?? ''}\n${email.bodyText ?? ''}`.trim()
  if (!haystack) return null
  const contextMatch = haystack.match(
    /(?:code|otp|pin|passcode|verification|verify|token|confirm)[^0-9\n]{0,28}\b(\d{4,8})\b/i,
  )
  if (contextMatch) return contextMatch[1]
  const subjMatch = (email.subject ?? '').match(/\b(\d{6})\b/)
  return subjMatch ? subjMatch[1] : null
}
