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
import { Modal } from '@/components/ui/Modal';
import { useLocalStorage } from '@/hooks/useLocalStorage';
import { useNotificationStore, useQuotaStore } from '@/stores';
import { useProviderBalances } from '@/hooks/useProviderBalances';
import { providerBalancesApi } from '@/services/api';
import { IconEye, IconEyeOff, IconRefreshCw } from '@/components/ui/icons';
import type { ProviderBalanceState } from '@/types';
import { QuotaProgressBar } from './QuotaCard';
import styles from '@/pages/QuotaPage.module.scss';

const SOURCE_LABEL_KEYS: Record<string, string> = {
  configured: 'provider_balance.source_configured',
  known: 'provider_balance.source_known',
  probe: 'provider_balance.source_probe'
};

const HIDDEN_STORAGE_KEY = 'providerBalance.hiddenProviders';
const UNHIDDEN_STORAGE_KEY = 'providerBalance.unhiddenProviders';

const PROGRESS_HIGH_THRESHOLD = 70;
const PROGRESS_MEDIUM_THRESHOLD = 30;

/** A provider whose balance could not be read is tucked into the hidden list by default. */
const isUnavailableState = (state: ProviderBalanceState): boolean => {
  if (state.status === 'error') return true;
  if (state.status !== 'success') return false;
  const hasParts = (state.parts ?? []).some((part) => !part.error && Boolean(part.text));
  return !state.text && !hasParts;
};

/** Remaining share from the source's used share, clamped to 0-100. */
const remainingPercentOf = (percent?: number | null): number | null => {
  if (typeof percent !== 'number' || !Number.isFinite(percent)) return null;
  return Math.max(0, Math.min(100, 100 - percent));
};

export function ProviderBalanceSection({ disabled }: { disabled: boolean }) {
  const { t } = useTranslation();
  const balances = useQuotaStore((state) => state.providerBalance);
  const setProviderBalance = useQuotaStore((state) => state.setProviderBalance);
  const showNotification = useNotificationStore((state) => state.showNotification);
  const { load } = useProviderBalances();
  const [refreshing, setRefreshing] = useState(false);
  const [hiddenOpen, setHiddenOpen] = useState(false);
  const [hiddenNames, setHiddenNames] = useLocalStorage<string[]>(HIDDEN_STORAGE_KEY, []);
  const [unhiddenNames, setUnhiddenNames] = useLocalStorage<string[]>(UNHIDDEN_STORAGE_KEY, []);

  const entries = useMemo(
    () =>
      Object.entries(balances).sort(([left], [right]) => left.localeCompare(right)),
    [balances]
  );

  const { visibleEntries, hiddenEntries } = useMemo(() => {
    const visible: [string, ProviderBalanceState][] = [];
    const hidden: [string, ProviderBalanceState][] = [];
    entries.forEach((entry) => {
      const [name, state] = entry;
      const userHidden = hiddenNames.includes(name);
      const unavailable = isUnavailableState(state) && !unhiddenNames.includes(name);
      if (userHidden || unavailable) {
        hidden.push(entry);
      } else {
        visible.push(entry);
      }
    });
    return { visibleEntries: visible, hiddenEntries: hidden };
  }, [entries, hiddenNames, unhiddenNames]);

  const hideProvider = useCallback(
    (name: string) => {
      setHiddenNames((prev) => (prev.includes(name) ? prev : [...prev, name]));
      setUnhiddenNames((prev) => prev.filter((item) => item !== name));
    },
    [setHiddenNames, setUnhiddenNames]
  );

  const unhideProvider = useCallback(
    (name: string) => {
      setHiddenNames((prev) => prev.filter((item) => item !== name));
      setUnhiddenNames((prev) => (prev.includes(name) ? prev : [...prev, name]));
    },
    [setHiddenNames, setUnhiddenNames]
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
    <>
      <Card
        title={
          <div className={styles.titleWrapper}>
            <span>{t('provider_balance.title')}</span>
            <span className={styles.countBadge}>{visibleEntries.length}</span>
          </div>
        }
        extra={
          <div className={styles.headerActions}>
            <Button
              variant="secondary"
              size="sm"
              className={styles.hiddenToggleButton}
              onClick={() => setHiddenOpen(true)}
              title={t('provider_balance.hidden_button_title')}
              aria-label={t('provider_balance.hidden_button_title')}
            >
              <IconEye size={16} />
              {t('provider_balance.hidden_button', { count: hiddenEntries.length })}
            </Button>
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
        {visibleEntries.length === 0 ? (
          <div className={styles.providerBalanceAllHidden}>
            {t('provider_balance.all_hidden')}
          </div>
        ) : (
          <div className={styles.providerBalanceGrid}>
            {visibleEntries.map(([name, state]) => (
              <ProviderBalanceCard
                key={name}
                name={name}
                state={state}
                disabled={disabled}
                onRefresh={() => void refreshOne(name)}
                onHide={() => hideProvider(name)}
              />
            ))}
          </div>
        )}
      </Card>

      <Modal
        open={hiddenOpen}
        title={t('provider_balance.hidden_title')}
        onClose={() => setHiddenOpen(false)}
        width={440}
      >
        {hiddenEntries.length === 0 ? (
          <div className={styles.hiddenProviderEmpty}>
            {t('provider_balance.hidden_empty')}
          </div>
        ) : (
          <div className={styles.hiddenProviderList}>
            {hiddenEntries.map(([name, state]) => (
              <div key={name} className={styles.hiddenProviderItem}>
                <div className={styles.hiddenProviderInfo}>
                  <span className={styles.hiddenProviderName}>{name}</span>
                  <span className={styles.hiddenProviderReason}>
                    {isUnavailableState(state)
                      ? t('provider_balance.hidden_reason_failed')
                      : t('provider_balance.hidden_reason_user')}
                  </span>
                </div>
                <Button
                  variant="secondary"
                  size="sm"
                  onClick={() => unhideProvider(name)}
                >
                  {t('provider_balance.unhide')}
                </Button>
              </div>
            ))}
          </div>
        )}
      </Modal>
    </>
  );
}

function ProviderBalanceCard({
  name,
  state,
  disabled,
  onRefresh,
  onHide
}: {
  name: string;
  state: ProviderBalanceState;
  disabled: boolean;
  onRefresh: () => void;
  onHide: () => void;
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
        <div className={styles.providerBalanceCardActions}>
          <Button
            variant="secondary"
            size="sm"
            onClick={onHide}
            disabled={disabled}
            title={t('provider_balance.hide')}
            aria-label={t('provider_balance.hide')}
          >
            <IconEyeOff size={14} />
          </Button>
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
              </div>
              <div className={styles.providerBalanceAmounts}>
                <span className={styles.providerBalanceRemaining}>{part.text}</span>
                {part.total ? (
                  <span className={styles.providerBalanceTotal}>{part.total}</span>
                ) : null}
              </div>
              {(() => {
                const remaining = remainingPercentOf(part.percent);
                if (remaining === null) return null;
                return (
                  <QuotaProgressBar
                    percent={remaining}
                    highThreshold={PROGRESS_HIGH_THRESHOLD}
                    mediumThreshold={PROGRESS_MEDIUM_THRESHOLD}
                  />
                );
              })()}
            </div>
          ))
        ) : (
          <div className={styles.quotaRow}>
            <div className={styles.quotaRowHeader}>
              <span className={styles.quotaModel}>{t('provider_balance.balance')}</span>
            </div>
            <div className={styles.providerBalanceAmounts}>
              <span className={styles.providerBalanceRemaining}>
                {state.text || t('provider_balance.empty')}
              </span>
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
