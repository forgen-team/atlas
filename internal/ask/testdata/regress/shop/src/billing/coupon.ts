export interface Coupon {
  code: string
  percentOff: number
  maxOff: number
}

export function applyCoupon(coupon: Coupon, total: number): number {
  const off = Math.min(Math.floor((total * coupon.percentOff) / 100), coupon.maxOff)
  return total - off
}
