import prisma from '@/lib/prisma';

export async function getWebsites(teamId?: string) {
  return prisma.client.website.findMany({ where: { teamId } });
}

export async function createWebsite(name: string) {
  return prisma.client.website.create({ data: { name } });
}

export async function deleteWebsite(websiteId: string) {
  return prisma.transaction(async tx => {
    return tx.website.delete({ where: { id: websiteId } });
  });
}
