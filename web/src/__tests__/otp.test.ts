import { describe, it, expect } from 'vitest'
import { extractOTPCode } from '@/lib/otp'

describe('extractOTPCode', () => {
  it('extracts OTP codes preceded by common verification keywords', () => {
    expect(extractOTPCode({ subject: 'Login verify', bodyText: 'Your verification code is 482910' })).toBe('482910')
    expect(extractOTPCode({ subject: 'PIN', bodyText: 'Use pin: 9182 to continue' })).toBe('9182')
  })

  it('extracts standalone 6-digit codes in subject lines', () => {
    expect(extractOTPCode({ subject: '123456 is your GitHub code', bodyText: '' })).toBe('123456')
  })

  it('returns null when no code exists', () => {
    expect(extractOTPCode({ subject: 'Weekly summary', bodyText: 'See you next week.' })).toBeNull()
    expect(extractOTPCode(null)).toBeNull()
  })
})
