export function computeTier(totalSpent: number): 'basic' | 'silver' | 'gold' {
  if (totalSpent >= 1000) return 'gold'
  if (totalSpent >= 300) return 'silver'
  return 'basic'
}
