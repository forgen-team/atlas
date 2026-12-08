import { db } from '../../db/client'
import { orders } from '../../db/schema'

export async function cancelOrder(orderId: string, reason: string) {
  await db.update(orders).set({ status: 'canceled', cancelReason: reason })
  return orderId
}
