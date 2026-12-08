import { useQuery } from '@tanstack/react-query';
import { useApi } from '../useApi';

export function useWebsitesQuery() {
  const { get } = useApi();
  return useQuery({ queryKey: ['websites'], queryFn: () => get('/websites') });
}
