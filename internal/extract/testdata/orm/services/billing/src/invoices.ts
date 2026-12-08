import { prisma } from './db'

export async function listInvoices(customerId: number) {
  return prisma.invoice.findMany({ where: { customerId }, include: { lines: true } })
}

export async function payInvoice(id: string) {
  return prisma.$transaction(async (tx) => {
    const inv = await tx.invoice.update({ where: { id }, data: { status: 'PAID' } })
    await tx.invoiceLine.deleteMany({ where: { invoiceId: id, amount: 0 } })
    return inv
  })
}

export class CustomerService {
  constructor(private readonly prisma: typeof import('./db').prisma) {}

  register(email: string) {
    return this.prisma.customer.upsert({ where: { email }, create: { email }, update: {} })
  }
}
