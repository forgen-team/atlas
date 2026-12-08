export async function GET(req: Request, { params }: { params: { id: string } }) {
  return Response.json({ id: params.id })
}

async function update(req: Request) {
  return Response.json(await req.json())
}

export { update as PATCH }
