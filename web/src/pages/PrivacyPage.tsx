import { useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/Button';
import { Card } from '@/components/ui/Card';
import { Input } from '@/components/ui/Input';
import { ToggleSwitch } from '@/components/ui/ToggleSwitch';
import { IconRefreshCw, IconShield } from '@/components/ui/icons';
import { privacyApi, type PrivacyEvent, type PrivacySettings } from '@/services/api/privacy';
import { useAuthStore, useConfigStore, useNotificationStore } from '@/stores';
import styles from './PrivacyPage.module.scss';

const DEFAULT_SETTINGS: PrivacySettings = {
  enabled: false,
  allowDegraded: false,
  restore: false,
  maxBytes: 1048576,
  concurrency: 2,
  timeoutMs: 5000,
  modelDir: '',
  keywords: [],
  thresholds: {},
};

function normalizeSettings(raw: PrivacySettings | null | undefined): PrivacySettings {
  return {
    ...DEFAULT_SETTINGS,
    ...(raw ?? {}),
    keywords: Array.isArray(raw?.keywords) ? raw?.keywords ?? [] : [],
  };
}

function formatHits(hits: Record<string, number>): string {
  const entries = Object.entries(hits ?? {}).filter(([, count]) => count > 0);
  if (entries.length === 0) return '—';
  return entries.map(([category, count]) => `${category}: ${count}`).join(', ');
}

export function PrivacyPage() {
  const { t } = useTranslation();
  const { showNotification } = useNotificationStore();
  const connectionStatus = useAuthStore((state) => state.connectionStatus);
  const clearCache = useConfigStore((state) => state.clearCache);
  const fetchConfig = useConfigStore((state) => state.fetchConfig);

  const [settings, setSettings] = useState<PrivacySettings>(DEFAULT_SETTINGS);
  const [savedSettings, setSavedSettings] = useState<PrivacySettings>(DEFAULT_SETTINGS);
  const [keywordsText, setKeywordsText] = useState('');
  const [events, setEvents] = useState<PrivacyEvent[]>([]);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [eventsLoading, setEventsLoading] = useState(true);
  const [error, setError] = useState('');
  const [eventsError, setEventsError] = useState('');

  const disabled = connectionStatus !== 'connected';
  const dirty = useMemo(
    () =>
      JSON.stringify(settings) !== JSON.stringify(savedSettings) ||
      keywordsText
        .split(/[\n,]/)
        .map((item) => item.trim())
        .filter(Boolean)
        .join('\n') !== (settings.keywords ?? []).join('\n'),
    [keywordsText, savedSettings, settings]
  );

  const loadSettings = useCallback(async () => {
    if (disabled) {
      setLoading(false);
      return;
    }
    setLoading(true);
    setError('');
    try {
      const raw = await privacyApi.getConfig();
      const normalized = normalizeSettings(raw);
      setSettings(normalized);
      setSavedSettings(normalized);
      setKeywordsText((normalized.keywords ?? []).join('\n'));
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setLoading(false);
    }
  }, [disabled]);

  const loadEvents = useCallback(async () => {
    if (disabled) {
      setEventsLoading(false);
      return;
    }
    setEventsLoading(true);
    setEventsError('');
    try {
      const response = await privacyApi.listEvents();
      setEvents(Array.isArray(response?.events) ? response.events : []);
    } catch (err: unknown) {
      setEventsError(err instanceof Error ? err.message : String(err));
    } finally {
      setEventsLoading(false);
    }
  }, [disabled]);

  useEffect(() => {
    void loadSettings();
    void loadEvents();
  }, [loadEvents, loadSettings]);

  const handleSave = async () => {
    setSaving(true);
    setError('');
    try {
      const keywords = keywordsText
        .split(/[\n,]/)
        .map((item) => item.trim())
        .filter(Boolean);
      const payload: PrivacySettings = {
        ...settings,
        maxBytes: Number(settings.maxBytes) || DEFAULT_SETTINGS.maxBytes,
        concurrency: Number(settings.concurrency) || DEFAULT_SETTINGS.concurrency,
        timeoutMs: Number(settings.timeoutMs) || DEFAULT_SETTINGS.timeoutMs,
        keywords,
      };
      await privacyApi.saveConfig(payload);
      setSettings(payload);
      setSavedSettings(payload);
      setKeywordsText(keywords.join('\n'));
      clearCache();
      await fetchConfig(undefined, true).catch(() => undefined);
      showNotification(t('privacy.saved'), 'success');
    } catch (err: unknown) {
      showNotification(
        `${t('notification.update_failed')}${err instanceof Error ? `: ${err.message}` : ''}`,
        'error'
      );
    } finally {
      setSaving(false);
    }
  };

  const updateSetting = <K extends keyof PrivacySettings>(key: K, value: PrivacySettings[K]) => {
    setSettings((current) => ({ ...current, [key]: value }));
  };

  return (
    <div className={styles.container}>
      <div className={styles.pageHeader}>
        <div>
          <h1 className={styles.pageTitle}>{t('privacy.title')}</h1>
          <p className={styles.description}>{t('privacy.description')}</p>
        </div>
        <div className={styles.headerActions}>
          <Button variant="secondary" size="sm" onClick={() => { void loadSettings(); void loadEvents(); }} disabled={disabled || loading || eventsLoading}>
            <IconRefreshCw size={16} />
            {t('common.refresh')}
          </Button>
          <Button onClick={() => void handleSave()} loading={saving} disabled={disabled || !dirty || loading}>
            {t('common.save')}
          </Button>
        </div>
      </div>

      {error ? <div className="error-box">{error}</div> : null}

      <Card title={<span className={styles.cardTitle}><IconShield size={18} />{t('privacy.settings_title')}</span>}>
        <div className={styles.settingsGrid}>
          <div className={styles.settingRow}>
            <div>
              <div className={styles.settingTitle}>{t('privacy.enabled')}</div>
              <div className={styles.settingHint}>{t('privacy.enabled_desc')}</div>
            </div>
            <ToggleSwitch
              checked={Boolean(settings.enabled)}
              disabled={disabled || loading}
              onChange={(value) => updateSetting('enabled', value)}
              ariaLabel={t('privacy.enabled')}
            />
          </div>
          <div className={styles.settingRow}>
            <div>
              <div className={styles.settingTitle}>{t('privacy.allow_degraded')}</div>
              <div className={styles.settingHint}>{t('privacy.allow_degraded_desc')}</div>
            </div>
            <ToggleSwitch
              checked={Boolean(settings.allowDegraded)}
              disabled={disabled || loading}
              onChange={(value) => updateSetting('allowDegraded', value)}
              ariaLabel={t('privacy.allow_degraded')}
            />
          </div>
          <div className={styles.settingRow}>
            <div>
              <div className={styles.settingTitle}>{t('privacy.restore')}</div>
              <div className={styles.settingHint}>{t('privacy.restore_desc')}</div>
            </div>
            <ToggleSwitch
              checked={Boolean(settings.restore)}
              disabled={disabled || loading}
              onChange={(value) => updateSetting('restore', value)}
              ariaLabel={t('privacy.restore')}
            />
          </div>
        </div>
        <div className={styles.formGrid}>
          <Input
            label={t('privacy.model_dir')}
            placeholder={t('privacy.model_dir_placeholder')}
            hint={t('privacy.model_dir_hint')}
            value={settings.modelDir ?? ''}
            onChange={(e) => updateSetting('modelDir', e.target.value)}
            disabled={disabled || loading}
          />
          <Input
            label={t('privacy.max_bytes')}
            type="number"
            min="1"
            value={String(settings.maxBytes ?? '')}
            onChange={(e) => updateSetting('maxBytes', Number(e.target.value))}
            disabled={disabled || loading}
          />
          <Input
            label={t('privacy.concurrency')}
            type="number"
            min="1"
            value={String(settings.concurrency ?? '')}
            onChange={(e) => updateSetting('concurrency', Number(e.target.value))}
            disabled={disabled || loading}
          />
          <Input
            label={t('privacy.timeout_ms')}
            type="number"
            min="1"
            value={String(settings.timeoutMs ?? '')}
            onChange={(e) => updateSetting('timeoutMs', Number(e.target.value))}
            disabled={disabled || loading}
          />
        </div>
        <div className="form-group">
          <label htmlFor="privacy-page-keywords">{t('privacy.keywords')}</label>
          <textarea
            id="privacy-page-keywords"
            className="input"
            rows={4}
            placeholder={t('privacy.keywords_placeholder')}
            value={keywordsText}
            onChange={(e) => setKeywordsText(e.target.value)}
            disabled={disabled || loading}
          />
          <div className="hint">{t('privacy.keywords_hint')}</div>
        </div>
      </Card>

      <Card
        title={<span className={styles.cardTitle}><IconShield size={18} />{t('privacy.events_title')}</span>}
        extra={
          <Button variant="secondary" size="sm" onClick={() => void loadEvents()} disabled={disabled || eventsLoading}>
            <IconRefreshCw size={15} />{t('common.refresh')}
          </Button>
        }
      >
        <div className={styles.eventsNote}>{t('privacy.events_note')}</div>
        {eventsError ? <div className="error-box">{eventsError}</div> : null}
        <div className={styles.tableWrap}>
          <table className={styles.table}>
            <thead>
              <tr>
                <th>{t('privacy.event_time')}</th>
                <th>{t('privacy.event_protocol')}</th>
                <th>{t('privacy.event_scan')}</th>
                <th>{t('privacy.event_hits')}</th>
                <th>{t('privacy.event_code')}</th>
                <th>{t('privacy.event_request_id')}</th>
              </tr>
            </thead>
            <tbody>
              {eventsLoading ? (
                <tr><td colSpan={6} className={styles.empty}>{t('common.loading')}</td></tr>
              ) : events.length === 0 ? (
                <tr><td colSpan={6} className={styles.empty}>{t('privacy.no_events')}</td></tr>
              ) : events.map((event, index) => (
                <tr key={`${event.time}-${event.requestId}-${index}`}>
                  <td>{event.time}</td>
                  <td>{event.protocol || '—'}</td>
                  <td><span className={styles.badge}>{event.scan || '—'}</span></td>
                  <td>{formatHits(event.hits)}</td>
                  <td>{event.code || '—'}</td>
                  <td className={styles.mono}>{event.requestId || '—'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Card>
    </div>
  );
}
