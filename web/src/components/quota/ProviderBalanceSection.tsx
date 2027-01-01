/**
 * Custom provider balance section.
 *
 * Merged into the quota management page so OpenAI-compatible providers
 * (relays and aggregators) show their remaining balance alongside the OAuth
 * quota cards. Hidden entirely when no custom provider is configured.
 */

import { useCallback, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Card } from '@/components/ui/Card';
import { Button } from '@/components/ui/Button';
import { useNotificationStore, useQuotaStore } from '@/stores';
import { useProviderBalances } from '@/hooks/useProviderBalances';
import { providerBalancesApi } from '@/services/api';
import { IconRefreshCw } from '@/components/ui/icons';
import type { ProviderBalanceState } from '@/types';
import styles from '@/pages/QuotaPage.module.scss';

const SOURCE_LABEL_KEYS: Record<string, string> = {
  configured: 'provider_balance.source_configured',
  known: 'provider_balance.source_known',
  probe: 'provider_balance.source_probe'
};

export function ProviderBalanceSection({ disabled }: { disabled: boolean }) {
  const { t } = useTranslation();
  const balances = useQuotaStore((state) => state.providerBalance);
  const setProviderBalance = useQuotaStore((state) => state.setProviderBalance);
  const showNotification = useNotificationStore((state) => state.showNotification);
  const { load } = useProviderBalances();
  const [refreshing, setRefreshing] = useState(false);

  const entries = useMemo(
    () =>
      Object.entries(balances).sort(([left], [right]) => left.localeCompare(right)),
    [balances]
  );

  const refreshOne = useCallback(
    async (name: string) => {
      if (disabled) return;
      setProviderBalance((prev) => ({
        ...prev,
        [name]: { ...(prev[name] ?? { text: '', parts: [] }), status: 'loading' }
      }));
      try {
        const result = await providerBalancesApi.fetch(name);
        const failed = Boolean(result?.error) && !result?.text;
        setProviderBalance((prev) => ({
          ...prev,
          [name]: {
            status: failed ? 'error' : 'success',
            text: result?.text ?? '',
            parts: result?.parts ?? [],
            source: result?.source,
            balanceUrl: result?.balance_url,
            error: result?.error,
            errorStatus: result?.status,
            observedAt: result?.observed_at
          }
        }));
        if (failed) {
          showNotification(
            t('provider_balance.refresh_failed', {
              name,
              message: result?.error ?? t('common.unknown_error')
            }),
            'error'
          );
        }
      } catch (err: unknown) {
        const message = err instanceof Error ? err.message : t('common.unknown_error');
        setProviderBalance((prev) => ({
          ...prev,
          [name]: {
            status: 'error',
            text: '',
            parts: [],
            error: message
          }
        }));
        showNotification(
          t('provider_balance.refresh_failed', { name, message }),
          'error'
        );
      }
    },
    [disabled, setProviderBalance, showNotification, t]
  );

  const refreshAll = useCallback(async () => {
    if (disabled || refreshing) return;
    setRefreshing(true);
    try {
      await load(true);
    } finally {
      setRefreshing(false);
    }
  }, [disabled, load, refreshing]);

  if (entries.length === 0) {
    return null;
  }

  return (
    <Card
      title={
        <div className={styles.titleWrapper}>
          <span>{t('provider_balance.title')}</span>
          <span className={styles.countBadge}>{entries.length}</span>
        </div>
      }
      extra={
        <div className={styles.headerActions}>
          <Button
            variant="secondary"
            size="sm"
            className={styles.refreshAllButton}
            onClick={() => void refreshAll()}
            disabled={disabled || refreshing}
            loading={refreshing}
            title={t('provider_balance.refresh_all')}
            aria-label={t('provider_balance.refresh_all')}
          >
            {!refreshing && <IconRefreshCw size={16} />}
            {t('provider_balance.refresh_all')}
          </Button>
        </div>
      }
    >
      <div className={styles.providerBalanceGrid}>
        {entries.map(([name, state]) => (
          <ProviderBalanceCard
            key={name}
            name={name}
            state={state}
            disabled={disabled}
            onRefresh={() => void refreshOne(name)}
          />
        ))}
      </div>
    </Card>
  );
}

function ProviderBalanceCard({
  name,
  state,
  disabled,
  onRefresh
}: {
  name: string;
  state: ProviderBalanceState;
  disabled: boolean;
  onRefresh: () => void;
}) {
  const { t } = useTranslation();
  const sourceLabel = state.source
    ? t(SOURCE_LABEL_KEYS[state.source] ?? 'provider_balance.source_configured')
    : '';
  const hasError = state.status === 'error';
  const parts = state.parts ?? [];

  return (
    <div className={styles.providerBalanceCard}>
      <div className={styles.cardHeader}>
        <span className={styles.fileName}>{name}</span>
        <Button
          variant="secondary"
          size="sm"
          onClick={onRefresh}
          disabled={disabled || state.status === 'loading'}
          title={t('provider_balance.refresh_one')}
          aria-label={t('provider_balance.refresh_one')}
        >
          <IconRefreshCw size={14} />
        </Button>
      </div>
      <div className={styles.quotaSection}>
        {state.status === 'loading' ? (
          <div className={styles.quotaMessage}>{t('provider_balance.loading')}</div>
        ) : hasError ? (
          <div className={styles.quotaError}>
            {t('provider_balance.load_failed', {
              message: state.error || t('common.unknown_error')
            })}
          </div>
        ) : parts.length > 0 ? (
          parts.map((part, index) => (
            <div key={`${part.label ?? 'part'}-${index}`} className={styles.quotaRow}>
              <div className={styles.quotaRowHeader}>
                <span className={styles.quotaModel}>{part.label || name}</span>
                <div className={styles.quotaMeta}>
                  <span className={styles.quotaPercent}>{part.text}</span>
                </div>
              </div>
            </div>
          ))
        ) : (
          <div className={styles.quotaRow}>
            <div className={styles.quotaRowHeader}>
              <span className={styles.quotaModel}>{t('provider_balance.balance')}</span>
              <div className={styles.quotaMeta}>
                <span className={styles.quotaPercent}>
                  {state.text || t('provider_balance.empty')}
                </span>
              </div>
            </div>
          </div>
        )}
        {sourceLabel && !hasError && state.status !== 'loading' ? (
          <div className={styles.providerBalanceSource}>{sourceLabel}</div>
        ) : null}
      </div>
    </div>
  );
}
