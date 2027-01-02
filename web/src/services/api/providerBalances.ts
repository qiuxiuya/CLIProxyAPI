/**
 * Custom provider balance API.
 *
 * Wraps the backend provider-balances routes for OpenAI-compatible providers
 * (relays and paid API aggregators).
 */

import type { AxiosRequestConfig } from 'axios';
import type { ProviderBalance, ProviderBalancePart, ProviderBalancesResponse } from '@/types';
import { apiClient } from './client';

const normalizePart = (value: unknown): ProviderBalancePart | null => {
  if (!value || typeof value !== 'object') return null;
  const record = value as Record<string, unknown>;
  const text = typeof record.text === 'string' ? record.text : '';
  const label = typeof record.label === 'string' ? record.label : undefined;
  const percentRaw = record.percent;
  const percent =
    typeof percentRaw === 'number' && Number.isFinite(percentRaw) ? percentRaw : undefined;
  const total = typeof record.total === 'string' ? record.total : undefined;
  const error = typeof record.error === 'string' ? record.error : undefined;
  return { label, text, percent: percent ?? null, total, error };
};

const normalizeBalance = (value: unknown): ProviderBalance | null => {
  if (!value || typeof value !== 'object') return null;
  const record = value as Record<string, unknown>;
  const name = typeof record.name === 'string' ? record.name : '';
  if (!name) return null;
  const partsRaw = Array.isArray(record.parts) ? record.parts : [];
  const parts = partsRaw
    .map((part) => normalizePart(part))
    .filter((part): part is ProviderBalancePart => part !== null);
  const statusRaw = record.status;
  const status =
    typeof statusRaw === 'number' && Number.isFinite(statusRaw) ? statusRaw : undefined;
  return {
    name,
    base_url: typeof record.base_url === 'string' ? record.base_url : undefined,
    text: typeof record.text === 'string' ? record.text : undefined,
    parts: parts.length > 0 ? parts : undefined,
    source: typeof record.source === 'string' ? record.source : undefined,
    balance_url: typeof record.balance_url === 'string' ? record.balance_url : undefined,
    error: typeof record.error === 'string' ? record.error : undefined,
    status,
    observed_at: typeof record.observed_at === 'string' ? record.observed_at : undefined
  };
};

export const providerBalancesApi = {
  /** Returns the cached balance snapshot for all configured custom providers. */
  list: async (options: { refresh?: boolean } = {}): Promise<ProviderBalancesResponse> => {
    const config: AxiosRequestConfig = {};
    if (options.refresh) {
      config.params = { refresh: 'true' };
    }
    const raw = await apiClient.get<Record<string, unknown>>('/provider-balances', config);
    const listRaw = Array.isArray(raw?.providers) ? (raw.providers as unknown[]) : [];
    const providers = listRaw
      .map((item) => normalizeBalance(item))
      .filter((item): item is ProviderBalance => item !== null);
    return {
      providers,
      updated_at: typeof raw?.updated_at === 'string' ? (raw.updated_at as string) : undefined
    };
  },

  /** Reads one provider's balance immediately and returns it. */
  fetch: async (name: string): Promise<ProviderBalance | null> => {
    const raw = await apiClient.post<Record<string, unknown>>(
      `/provider-balances/fetch?name=${encodeURIComponent(name)}`,
      {}
    );
    return normalizeBalance(raw);
  }
};
