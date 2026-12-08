export async function verifyPassword(email: string, password: string): Promise<boolean> {
  return email.length > 0 && password.length >= 8
}
