/**
 * Shared hook for reading custom provider (OpenAI-compatible) balances.
 *
 * Both the quota management page and the sidebar consume the same cached
 * snapshot returned by the backend, so a single load feeds every surface.
 */

import { useCallback, useEffect, useRef } from 'react';
import { useTranslation } from 'react-i18next';
import type { ProviderBalance, ProviderBalancePart } from '@/types';
import { useAuthStore, useQuotaStore } from '@/stores';
import { providerBalancesApi } from '@/services/api';

export interface ProviderBalanceSnapshot {
  providers: ProviderBalance[];
  updatedAt: string | null;
}

const toState = (balance: ProviderBalance) => {
  const parts: ProviderBalancePart[] = balance.parts ?? [];
  const text = balance.text ?? '';
  const failed = Boolean(balance.error) && !text;
  return {
    status: failed ? ('error' as const) : ('success' as const),
    text,
    parts,
    source: balance.source,
    balanceUrl: balance.balance_url,
    error: balance.error,
    errorStatus: balance.status,
    observedAt: balance.observed_at
  };
};

/**
 * Loads the provider balance snapshot into the quota store and exposes a
 * refresh callback. `enabled` gates the initial load (e.g. connection check).
 */
export function useProviderBalances(options: { enabled?: boolean } = {}) {
  const enabled = options.enabled ?? true;
  const { t } = useTranslation();
  const connectionStatus = useAuthStore((state) => state.connectionStatus);
  const setProviderBalance = useQuotaStore((state) => state.setProviderBalance);
  const loadingRef = useRef(false);

  const load = useCallback(
    async (force = false) => {
      if (!enabled || connectionStatus !== 'connected') return;
      if (loadingRef.current) return;
      loadingRef.current = true;
      try {
        const snapshot = await providerBalancesApi.list({ refresh: force });
        const next: Record<string, ReturnType<typeof toState>> = {};
        snapshot.providers.forEach((balance) => {
          next[balance.name] = toState(balance);
        });
        setProviderBalance((prev) => ({ ...prev, ...next }));
      } catch (err: unknown) {
        // A missing endpoint (older backend) must not surface as a UI error;
        // balances simply stay unavailable.
        const message = err instanceof Error ? err.message : t('common.unknown_error');
        if (import.meta.env.DEV) {
          console.warn('provider balances unavailable:', message);
        }
      } finally {
        loadingRef.current = false;
      }
    },
    [connectionStatus, enabled, setProviderBalance, t]
  );

  useEffect(() => {
    void load(false);
  }, [load]);

  return { load };
}
