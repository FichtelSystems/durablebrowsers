import { httpClient, type Client } from './client';

export async function getClient(): Promise<Client> {
  if (import.meta.env.MODE === 'mock') return (await import('./mock')).mockClient();
  return httpClient();
}
