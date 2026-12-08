import { httpDelete, httpGet, httpPost } from '@/lib/fetch';

export function useApi() {
  return {
    get: (url: string) => httpGet(`/api${url}`),
    post: (url: string, body: object) => httpPost(`/api${url}`, body),
    del: (url: string) => httpDelete(`/api${url}`),
  };
}
