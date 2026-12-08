import { pgTable, serial, text, integer } from 'drizzle-orm/pg-core'

export const orders = pgTable('orders', {
  id: serial('id').primaryKey(),
  status: text('status'),
  cancelReason: text('cancel_reason'),
})

export const refundRequests = pgTable('refund_requests', {
  id: serial('id').primaryKey(),
  orderId: text('order_id'),
  amount: integer('amount'),
  status: text('status'),
})
