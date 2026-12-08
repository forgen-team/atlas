import { deleteWebsite } from '@/queries/prisma/website';

export async function DELETE(request: Request, { params }: { params: Promise<{ websiteId: string }> }) {
  const { websiteId } = await params;
  return Response.json(await deleteWebsite(websiteId));
}
