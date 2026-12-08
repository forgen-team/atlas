import { sendEmail } from '../notify/email'

export async function inviteTeamMember(teamId: string, email: string, role: 'member' | 'owner') {
  const link = `/teams/${teamId}/join`
  await sendEmail(email, 'You are invited', link)
  return { teamId, email, role }
}
