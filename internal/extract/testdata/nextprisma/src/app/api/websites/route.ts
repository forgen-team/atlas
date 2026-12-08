import { createWebsite, getWebsites } from '@/queries/prisma/website';

export async function GET(request: Request) {
  return Response.json(await getWebsites());
}

export const POST = async (request: Request) => {
  const { name } = await request.json();
  return Response.json(await createWebsite(name));
};
