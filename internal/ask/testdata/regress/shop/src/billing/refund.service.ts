import { db } from '../../db/client'
import { refundRequests } from '../../db/schema'

export async function refundPayment(orderId: string, amount: number, paidAmount: number) {
  if (amount > paidAmount) {
    throw new Error('refund exceeds the paid amount')
  }
  await db.insert(refundRequests).values({ orderId, amount, status: 'pending' })
  return { orderId, amount }
}
