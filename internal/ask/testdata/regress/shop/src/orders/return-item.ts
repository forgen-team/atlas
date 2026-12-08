export function returnItem(orderId: string, sku: string, days: number) {
  if (days > 14) {
    return { ok: false, why: 'window closed' }
  }
  return { ok: true, orderId, sku }
}
