export function resetPassword(token: string, newPassword: string, expiresAt: number) {
  if (Date.now() > expiresAt) {
    throw new Error('reset token expired')
  }
  return { token, length: newPassword.length }
}
