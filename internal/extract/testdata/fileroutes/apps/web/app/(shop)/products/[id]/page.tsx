import { getProduct } from '../../../../lib/api'

export default async function ProductPage({ params }: { params: { id: string } }) {
  const p = await getProduct(params.id)
  return <h1>{p.name}</h1>
}
