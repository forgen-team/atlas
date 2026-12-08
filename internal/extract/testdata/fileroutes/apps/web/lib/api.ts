export async function getProduct(id: string) {
  const res = await fetch(`/api/products/${id}`)
  return res.json()
}

export async function placeOrder(body: unknown) {
  return fetch('/api/orders', { method: 'POST', body: JSON.stringify(body) })
}
