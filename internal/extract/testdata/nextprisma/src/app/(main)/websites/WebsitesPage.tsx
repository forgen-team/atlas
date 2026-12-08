import { useApi, useWebsitesQuery } from '@/components/hooks';

export function WebsitesPage() {
  const { data } = useWebsitesQuery();
  const { del } = useApi();
  const onDelete = (websiteId: string) => del(`/websites/${websiteId}`);
  return <button onClick={() => onDelete(data[0].id)}>{data.length}</button>;
}
