import { PrismaClient } from '@prisma/client';

const client = new PrismaClient();

function transaction(fn: (tx: any) => Promise<any>) {
  return client.$transaction(fn);
}

export default { client, transaction };
