import { verifyPassword } from './password'

export async function signIn(email: string, password: string) {
  const ok = await verifyPassword(email, password)
  if (!ok) {
    throw new Error('invalid credentials')
  }
  return { email }
}
