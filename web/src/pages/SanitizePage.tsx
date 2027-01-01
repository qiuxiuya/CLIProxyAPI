import { useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/Button';
import { Card } from '@/components/ui/Card';
import { Input } from '@/components/ui/Input';
import { ToggleSwitch } from '@/components/ui/ToggleSwitch';
import { IconRefreshCw, IconShield } from '@/components/ui/icons';
import {
  sanitizeApi,
  type SanitizeModelStatus,
  type SanitizePreviewResponse,
  type SanitizeRecord,
  type SanitizeRule,
  type SanitizeSettings,
  type SanitizeSummary
} from '@/services/api/sanitize';
import { useAuthStore, useConfigStore, useNotificationStore } from '@/stores';
import styles from './SanitizePage.module.scss';

const DEFAULT_SETTINGS: SanitizeSettings = {
  enabled: false,
  secrets: true,
  personal: false,
  words: [],
  wordsAnyCase: false,
  wordsWhole: false,
  rules: [],
  kinds: {},
  actions: {},
  allow: [],
  shape: false,
  noRestore: false,
  maxBytes: 4194304,
  strict: false,
  model: false,
  modelDir: '',
  minScore: 0.8,
  timeoutMs: 2000,
  allowDegraded: true
};

function normalizeSettings(raw: SanitizeSettings | null | undefined): SanitizeSettings {
  return {
    ...DEFAULT_SETTINGS,
    ...(raw ?? {}),
    words: Array.isArray(raw?.words) ? raw?.words ?? [] : [],
    rules: Array.isArray(raw?.rules) ? raw?.rules ?? [] : [],
    allow: Array.isArray(raw?.allow) ? raw?.allow ?? [] : []
  };
}

function splitLines(text: string): string[] {
  return text
    .split(/[\n,]/)
    .map((item) => item.trim())
    .filter(Boolean);
}

function rulesToText(rules: SanitizeRule[]): string {
  return rules
    .map((rule) => {
      if (rule.prefix) return `${rule.kind}=prefix:${rule.prefix}`;
      if (rule.regex) return `${rule.kind}=regex:${rule.regex}`;
      return rule.kind;
    })
    .join('\n');
}

function textToRules(text: string): SanitizeRule[] {
  const rules: SanitizeRule[] = [];
  for (const line of text.split('\n')) {
    const trimmed = line.trim();
    if (!trimmed) continue;
    const eq = trimmed.indexOf('=');
    if (eq < 0) {
      rules.push({ kind: trimmed });
      continue;
    }
    const kind = trimmed.slice(0, eq).trim();
    const spec = trimmed.slice(eq + 1).trim();
    if (spec.startsWith('prefix:')) {
      rules.push({ kind, prefix: spec.slice('prefix:'.length).trim() });
    } else if (spec.startsWith('regex:')) {
      rules.push({ kind, regex: spec.slice('regex:'.length).trim() });
    } else {
      rules.push({ kind, regex: spec });
    }
  }
  return rules;
}

function formatSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '—';
  if (bytes >= 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  return `${Math.round(bytes / 1024)} KB`;
}

export function SanitizePage() {
  const { t } = useTranslation();
  const { showNotification } = useNotificationStore();
  const connectionStatus = useAuthStore((state) => state.connectionStatus);
  const clearCache = useConfigStore((state) => state.clearCache);
  const fetchConfig = useConfigStore((state) => state.fetchConfig);

  const [settings, setSettings] = useState<SanitizeSettings>(DEFAULT_SETTINGS);
  const [savedSettings, setSavedSettings] = useState<SanitizeSettings>(DEFAULT_SETTINGS);
  const [wordsText, setWordsText] = useState('');
  const [allowText, setAllowText] = useState('');
  const [rulesText, setRulesText] = useState('');
  const [modelStatus, setModelStatus] = useState<SanitizeModelStatus | null>(null);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [fetchingModel, setFetchingModel] = useState(false);
  const [error, setError] = useState('');

  const [summaryDays, setSummaryDays] = useState(7);
  const [summary, setSummary] = useState<SanitizeSummary | null>(null);
  const [records, setRecords] = useState<SanitizeRecord[]>([]);
  const [recordsMore, setRecordsMore] = useState(false);
  const [recordsLoading, setRecordsLoading] = useState(false);
  const [filterKind, setFilterKind] = useState('');
  const [filterBy, setFilterBy] = useState('');
  const [filterQ, setFilterQ] = useState('');
  const [onlyBlocked, setOnlyBlocked] = useState(false);
  const [selectedRecord, setSelectedRecord] = useState<SanitizeRecord | null>(null);
  const [revealed, setRevealed] = useState<Record<string, string>>({});
  const [previewText, setPreviewText] = useState('');
  const [previewResult, setPreviewResult] = useState<SanitizePreviewResponse | null>(null);
  const [previewing, setPreviewing] = useState(false);
  const [clearing, setClearing] = useState(false);

  const disabled = connectionStatus !== 'connected';
  const dirty = useMemo(
    () =>
      JSON.stringify(settings) !== JSON.stringify(savedSettings) ||
      wordsText !== (settings.words ?? []).join('\n') ||
      allowText !== (settings.allow ?? []).join('\n') ||
      rulesText !== rulesToText(settings.rules ?? []),
    [allowText, rulesText, savedSettings, settings, wordsText]
  );

  const loadModel = useCallback(async () => {
    if (disabled) return;
    try {
      setModelStatus(await sanitizeApi.getModel());
    } catch {
      setModelStatus(null);
    }
  }, [disabled]);

  const loadSettings = useCallback(async () => {
    if (disabled) {
      setLoading(false);
      return;
    }
    setLoading(true);
    setError('');
    try {
      const normalized = normalizeSettings(await sanitizeApi.getConfig());
      setSettings(normalized);
      setSavedSettings(normalized);
      setWordsText((normalized.words ?? []).join('\n'));
      setAllowText((normalized.allow ?? []).join('\n'));
      setRulesText(rulesToText(normalized.rules ?? []));
      await loadModel();
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setLoading(false);
    }
  }, [disabled, loadModel]);

  const loadRecords = useCallback(
    async (before?: string) => {
      if (disabled) return;
      setRecordsLoading(true);
      try {
        const res = await sanitizeApi.getRecords({
          before,
          limit: 50,
          kind: filterKind || undefined,
          by: filterBy || undefined,
          blocked: onlyBlocked || undefined,
          q: filterQ.trim() || undefined
        });
        setRecords((current) => (before ? [...current, ...res.records] : res.records));
        setRecordsMore(Boolean(res.more));
      } catch {
        if (!before) setRecords([]);
        setRecordsMore(false);
      } finally {
        setRecordsLoading(false);
      }
    },
    [disabled, filterKind, filterBy, onlyBlocked, filterQ]
  );

  const loadSummary = useCallback(async () => {
    if (disabled) return;
    try {
      setSummary(await sanitizeApi.getSummary(summaryDays));
    } catch {
      setSummary(null);
    }
  }, [disabled, summaryDays]);

  useEffect(() => {
    void loadSettings();
  }, [loadSettings]);

  useEffect(() => {
    void loadSummary();
  }, [loadSummary]);

  useEffect(() => {
    void loadRecords();
  }, [loadRecords]);

  useEffect(() => {
    if (disabled) return;
    const timer = window.setInterval(() => {
      void loadSummary();
      void loadRecords();
    }, 15000);
    return () => window.clearInterval(timer);
  }, [disabled, loadSummary, loadRecords]);

  const handlePreview = async () => {
    if (!previewText.trim()) return;
    setPreviewing(true);
    try {
      setPreviewResult(await sanitizeApi.preview(previewText));
    } catch (err: unknown) {
      showNotification(
        `${t('notification.update_failed')}${err instanceof Error ? `: ${err.message}` : ''}`,
        'error'
      );
    } finally {
      setPreviewing(false);
    }
  };

  const handleReveal = async (placeholder: string) => {
    if (revealed[placeholder] !== undefined) {
      setRevealed((current) => {
        const next = { ...current };
        delete next[placeholder];
        return next;
      });
      return;
    }
    try {
      const res = await sanitizeApi.getValue(placeholder);
      setRevealed((current) => ({ ...current, [placeholder]: res.value }));
    } catch {
      showNotification(t('sanitize.value_unavailable'), 'error');
    }
  };

  const handleClearRecords = async () => {
    setClearing(true);
    try {
      await sanitizeApi.clearRecords();
      setRecords([]);
      setRecordsMore(false);
      setSummary(null);
      setSelectedRecord(null);
      setRevealed({});
      showNotification(t('sanitize.records_cleared'), 'success');
      void loadSummary();
    } catch (err: unknown) {
      showNotification(
        `${t('notification.update_failed')}${err instanceof Error ? `: ${err.message}` : ''}`,
        'error'
      );
    } finally {
      setClearing(false);
    }
  };

  const updateSetting = <K extends keyof SanitizeSettings>(key: K, value: SanitizeSettings[K]) => {
    setSettings((current) => ({ ...current, [key]: value }));
  };

  const handleSave = async () => {
    setSaving(true);
    setError('');
    try {
      const payload: SanitizeSettings = {
        ...settings,
        words: splitLines(wordsText),
        allow: splitLines(allowText),
        rules: textToRules(rulesText),
        minScore: Number(settings.minScore) || DEFAULT_SETTINGS.minScore,
        maxBytes: Number(settings.maxBytes) || DEFAULT_SETTINGS.maxBytes,
        timeoutMs: Number(settings.timeoutMs) || DEFAULT_SETTINGS.timeoutMs
      };
      const saved = normalizeSettings(await sanitizeApi.saveConfig(payload));
      setSettings(saved);
      setSavedSettings(saved);
      setWordsText((saved.words ?? []).join('\n'));
      setAllowText((saved.allow ?? []).join('\n'));
      setRulesText(rulesToText(saved.rules ?? []));
      clearCache();
      await fetchConfig(undefined, true).catch(() => undefined);
      showNotification(t('sanitize.saved'), 'success');
    } catch (err: unknown) {
      showNotification(
        `${t('notification.update_failed')}${err instanceof Error ? `: ${err.message}` : ''}`,
        'error'
      );
    } finally {
      setSaving(false);
    }
  };

  const handleFetchModel = async () => {
    setFetchingModel(true);
    try {
      const status = await sanitizeApi.fetchModel();
      setModelStatus(status);
      showNotification(t('sanitize.model_fetch_started'), 'success');
    } catch (err: unknown) {
      showNotification(
        `${t('notification.update_failed')}${err instanceof Error ? `: ${err.message}` : ''}`,
        'error'
      );
    } finally {
      setFetchingModel(false);
    }
  };

  return (
    <div className={styles.container}>
      <div className={styles.pageHeader}>
        <div>
          <h1 className={styles.pageTitle}>{t('sanitize.title')}</h1>
          <p className={styles.description}>{t('sanitize.description')}</p>
        </div>
        <div className={styles.headerActions}>
          <Button
            variant="secondary"
            size="sm"
            onClick={() => void loadSettings()}
            disabled={disabled || loading}
          >
            <IconRefreshCw size={16} />
            {t('common.refresh')}
          </Button>
          <Button onClick={() => void handleSave()} loading={saving} disabled={disabled || !dirty || loading}>
            {t('common.save')}
          </Button>
        </div>
      </div>

      {error ? <div className="error-box">{error}</div> : null}

      <Card title={<span><IconShield size={18} /> {t('sanitize.records_title')}</span>}>
        <div className={styles.toolbar}>
          <div className={styles.segmented}>
            {[7, 30].map((days) => (
              <button
                key={days}
                type="button"
                className={days === summaryDays ? `${styles.segBtn} ${styles.segBtnActive}` : styles.segBtn}
                onClick={() => setSummaryDays(days)}
              >
                {t('sanitize.days', { days })}
              </button>
            ))}
          </div>
          <span className={styles.spacer} />
          <Button
            variant="secondary"
            size="sm"
            onClick={() => {
              void loadSummary();
              void loadRecords();
            }}
            disabled={disabled || recordsLoading}
          >
            <IconRefreshCw size={15} />
            {t('common.refresh')}
          </Button>
          <Button
            variant="secondary"
            size="sm"
            onClick={() => void handleClearRecords()}
            loading={clearing}
            disabled={disabled}
          >
            {t('sanitize.records_clear')}
          </Button>
        </div>

        {summary ? (
          <div className={styles.summaryGrid}>
            <div className={styles.statCard}>
              <div className={styles.statValue}>{summary.n.toLocaleString()}</div>
              <div className={styles.statLabel}>{t('sanitize.stat_values_masked')}</div>
            </div>
            <div className={styles.statCard}>
              <div className={styles.statValue}>{summary.distinct.toLocaleString()}</div>
              <div className={styles.statLabel}>{t('sanitize.stat_distinct')}</div>
            </div>
            <div className={styles.statCard}>
              <div className={styles.statValue}>{summary.requests.toLocaleString()}</div>
              <div className={styles.statLabel}>{t('sanitize.stat_requests')}</div>
            </div>
            <div className={styles.statCard}>
              <div className={styles.statValue}>{summary.blocked ?? 0}</div>
              <div className={styles.statLabel}>{t('sanitize.stat_blocked')}</div>
            </div>
            <div className={styles.statCard}>
              <div className={styles.statValue}>{summary.putBack ?? 0}</div>
              <div className={styles.statLabel}>{t('sanitize.stat_restored')}</div>
            </div>
          </div>
        ) : null}

        <div className={styles.toolbar}>
          <input
            className="input"
            placeholder={t('sanitize.filter_q_placeholder')}
            value={filterQ}
            onChange={(e) => setFilterQ(e.target.value)}
            style={{ width: 200 }}
          />
          <input
            className="input"
            placeholder={t('sanitize.filter_kind_placeholder')}
            value={filterKind}
            onChange={(e) => setFilterKind(e.target.value)}
            style={{ width: 130 }}
          />
          <input
            className="input"
            placeholder={t('sanitize.filter_by_placeholder')}
            value={filterBy}
            onChange={(e) => setFilterBy(e.target.value)}
            style={{ width: 110 }}
          />
          <label className={styles.checkboxLabel}>
            <input
              type="checkbox"
              checked={onlyBlocked}
              onChange={(e) => setOnlyBlocked(e.target.checked)}
            />
            {t('sanitize.filter_blocked')}
          </label>
        </div>

        <div className={styles.tableWrap}>
          <table className={styles.recordsTable}>
            <thead>
              <tr>
                <th>{t('sanitize.col_time')}</th>
                <th>{t('sanitize.col_path')}</th>
                <th>{t('sanitize.col_model')}</th>
                <th>{t('sanitize.col_count')}</th>
                <th>{t('sanitize.col_values')}</th>
                <th>{t('sanitize.col_status')}</th>
              </tr>
            </thead>
            <tbody>
              {records.length === 0 ? (
                <tr>
                  <td colSpan={6} className={styles.empty}>
                    {recordsLoading ? t('sanitize.records_loading') : t('sanitize.records_empty')}
                  </td>
                </tr>
              ) : (
                records.flatMap((record) => {
                  const recordKey = String(record.key);
                  const isSelected =
                    selectedRecord !== null && String(selectedRecord.key) === recordKey;
                  const rows = [
                    <tr
                      key={recordKey}
                      onClick={() => {
                        setSelectedRecord(record);
                        setRevealed({});
                      }}
                      style={{ cursor: 'pointer' }}
                    >
                      <td>{new Date(record.t).toLocaleString()}</td>
                      <td className={styles.mono}>{record.path ?? '—'}</td>
                      <td className={styles.mono}>{record.model ?? '—'}</td>
                      <td>{record.n}</td>
                      <td>
                        {(record.values ?? []).slice(0, 4).map((v, i) => (
                          <span
                            key={`${v.p}-${i}`}
                            className={
                              v.a === 'block'
                                ? `${styles.chip} ${styles.chipBlock}`
                                : v.a === 'warn'
                                  ? `${styles.chip} ${styles.chipWarn}`
                                  : styles.chip
                            }
                            title={`${v.k} · ${v.b}${v.h ? ` · ${v.h}…` : ''} · ${v.l}`}
                          >
                            {v.k}
                          </span>
                        ))}
                        {(record.values ?? []).length > 4 ? (
                          <span className={styles.mono}>+{(record.values ?? []).length - 4}</span>
                        ) : null}
                      </td>
                      <td>
                        {record.blocked ? (
                          <span className={`${styles.badge} ${styles.chipBlock}`}>
                            {t('sanitize.status_blocked')}
                          </span>
                        ) : (
                          <span className={`${styles.badge} ${styles.badgeOk}`}>
                            {t('sanitize.status_masked')}
                          </span>
                        )}
                      </td>
                    </tr>
                  ];
                  if (!isSelected) return rows;
                  rows.push(
                    <tr key={`${recordKey}-details`}>
                      <td colSpan={6}>
                        <div className={styles.recordDetails}>
                          <div className={styles.toolbar}>
                            <strong>{t('sanitize.record_detail_title')}</strong>
                            <span className={styles.mono}>{record.requestId || '—'}</span>
                            <span className={styles.spacer} />
                            <Button
                              variant="secondary"
                              size="sm"
                              onClick={() => setSelectedRecord(null)}
                            >
                              {t('common.close')}
                            </Button>
                          </div>
                          {(record.values ?? []).map((v, i) => (
                            <div key={`${v.p}-${i}`} className={styles.recordValueRow}>
                              <span className={styles.chip}>{v.k}</span>
                              <span className={styles.mono}>{v.b}</span>
                              <span className={styles.detailValue}>{v.p}</span>
                              <span className={styles.mono}>
                                {v.n}×{v.h ? ` ${v.h}…` : ''} · {v.l}
                              </span>
                              <Button
                                variant="secondary"
                                size="sm"
                                onClick={() => void handleReveal(v.p)}
                              >
                                {revealed[v.p] !== undefined
                                  ? t('sanitize.hide_value')
                                  : t('sanitize.reveal_value')}
                              </Button>
                              {revealed[v.p] !== undefined ? (
                                <span className={styles.detailValue}>{revealed[v.p]}</span>
                              ) : null}
                            </div>
                          ))}
                        </div>
                      </td>
                    </tr>
                  );
                  return rows;
                })
              )}
            </tbody>
          </table>
        </div>
        {recordsMore ? (
          <div className={styles.pagination}>
            <Button
              variant="secondary"
              size="sm"
              disabled={recordsLoading}
              onClick={() => {
                const last = records[records.length - 1];
                if (last) void loadRecords(String(last.key));
              }}
            >
              {t('sanitize.load_more')}
            </Button>
          </div>
        ) : null}

      </Card>

      <Card title={<span>{t('sanitize.preview_title')}</span>}>
        <div className="form-group">
          <textarea
            className="input"
            rows={4}
            placeholder={t('sanitize.preview_placeholder')}
            value={previewText}
            onChange={(e) => setPreviewText(e.target.value)}
          />
        </div>
        <div className={styles.toolbar}>
          <Button size="sm" loading={previewing} onClick={() => void handlePreview()}>
            {t('sanitize.preview_run')}
          </Button>
        </div>
        {previewResult ? (
          <>
            <div className={styles.previewResult}>{previewResult.text}</div>
            {previewResult.hits.length > 0 ? (
              <div className={styles.toolbar} style={{ marginTop: 10 }}>
                {previewResult.hits.map((h, i) => (
                  <span
                    key={`${h.placeholder}-${i}`}
                    className={
                      h.action === 'block'
                        ? `${styles.chip} ${styles.chipBlock}`
                        : h.action === 'warn'
                          ? `${styles.chip} ${styles.chipWarn}`
                          : styles.chip
                    }
                  >
                    {h.kind} · {h.by}
                    {h.head ? ` · ${h.head}…` : ''}
                  </span>
                ))}
              </div>
            ) : null}
          </>
        ) : null}
      </Card>

      <Card title={<span><IconShield size={18} /> {t('sanitize.settings_title')}</span>}>
        <div className={styles.settingsGrid}>
          <div className={styles.settingRow}>
            <div>
              <div className={styles.settingTitle}>{t('sanitize.enabled')}</div>
              <div className={styles.settingHint}>{t('sanitize.enabled_desc')}</div>
            </div>
            <ToggleSwitch
              checked={Boolean(settings.enabled)}
              disabled={disabled || loading}
              onChange={(value) => updateSetting('enabled', value)}
              ariaLabel={t('sanitize.enabled')}
            />
          </div>
          <div className={styles.settingRow}>
            <div>
              <div className={styles.settingTitle}>{t('sanitize.secrets')}</div>
              <div className={styles.settingHint}>{t('sanitize.secrets_desc')}</div>
            </div>
            <ToggleSwitch
              checked={Boolean(settings.secrets)}
              disabled={disabled || loading}
              onChange={(value) => updateSetting('secrets', value)}
              ariaLabel={t('sanitize.secrets')}
            />
          </div>
          <div className={styles.settingRow}>
            <div>
              <div className={styles.settingTitle}>{t('sanitize.personal')}</div>
              <div className={styles.settingHint}>{t('sanitize.personal_desc')}</div>
            </div>
            <ToggleSwitch
              checked={Boolean(settings.personal)}
              disabled={disabled || loading}
              onChange={(value) => updateSetting('personal', value)}
              ariaLabel={t('sanitize.personal')}
            />
          </div>
          <div className={styles.settingRow}>
            <div>
              <div className={styles.settingTitle}>{t('sanitize.no_restore')}</div>
              <div className={styles.settingHint}>{t('sanitize.no_restore_desc')}</div>
            </div>
            <ToggleSwitch
              checked={Boolean(settings.noRestore)}
              disabled={disabled || loading}
              onChange={(value) => updateSetting('noRestore', value)}
              ariaLabel={t('sanitize.no_restore')}
            />
          </div>
          <div className={styles.settingRow}>
            <div>
              <div className={styles.settingTitle}>{t('sanitize.model')}</div>
              <div className={styles.settingHint}>{t('sanitize.model_desc')}</div>
            </div>
            <ToggleSwitch
              checked={Boolean(settings.model)}
              disabled={disabled || loading}
              onChange={(value) => updateSetting('model', value)}
              ariaLabel={t('sanitize.model')}
            />
          </div>
          <div className={styles.settingRow}>
            <div>
              <div className={styles.settingTitle}>{t('sanitize.allow_degraded')}</div>
              <div className={styles.settingHint}>{t('sanitize.allow_degraded_desc')}</div>
            </div>
            <ToggleSwitch
              checked={Boolean(settings.allowDegraded)}
              disabled={disabled || loading}
              onChange={(value) => updateSetting('allowDegraded', value)}
              ariaLabel={t('sanitize.allow_degraded')}
            />
          </div>
        </div>

        <div className={styles.formGrid}>
          <Input
            label={t('sanitize.model_dir')}
            placeholder={t('sanitize.model_dir_placeholder')}
            hint={t('sanitize.model_dir_hint')}
            value={settings.modelDir ?? ''}
            onChange={(e) => updateSetting('modelDir', e.target.value)}
            disabled={disabled || loading}
          />
          <Input
            label={t('sanitize.min_score')}
            type="number"
            step="0.05"
            min="0"
            max="1"
            value={String(settings.minScore ?? '')}
            onChange={(e) => updateSetting('minScore', Number(e.target.value))}
            disabled={disabled || loading}
          />
          <Input
            label={t('sanitize.timeout_ms')}
            type="number"
            min="0"
            value={String(settings.timeoutMs ?? '')}
            onChange={(e) => updateSetting('timeoutMs', Number(e.target.value))}
            disabled={disabled || loading}
          />
          <Input
            label={t('sanitize.max_bytes')}
            type="number"
            min="1"
            value={String(settings.maxBytes ?? '')}
            onChange={(e) => updateSetting('maxBytes', Number(e.target.value))}
            disabled={disabled || loading}
          />
        </div>

        <div className="form-group">
          <label htmlFor="sanitize-words">{t('sanitize.words')}</label>
          <textarea
            id="sanitize-words"
            className="input"
            rows={3}
            placeholder={t('sanitize.words_placeholder')}
            value={wordsText}
            onChange={(e) => setWordsText(e.target.value)}
            disabled={disabled || loading}
          />
          <div className="hint">{t('sanitize.words_hint')}</div>
        </div>

        <div className="form-group">
          <label htmlFor="sanitize-allow">{t('sanitize.allow')}</label>
          <textarea
            id="sanitize-allow"
            className="input"
            rows={2}
            placeholder={t('sanitize.allow_placeholder')}
            value={allowText}
            onChange={(e) => setAllowText(e.target.value)}
            disabled={disabled || loading}
          />
          <div className="hint">{t('sanitize.allow_hint')}</div>
        </div>

        <div className="form-group">
          <label htmlFor="sanitize-rules">{t('sanitize.rules')}</label>
          <textarea
            id="sanitize-rules"
            className="input"
            rows={3}
            placeholder={t('sanitize.rules_placeholder')}
            value={rulesText}
            onChange={(e) => setRulesText(e.target.value)}
            disabled={disabled || loading}
          />
          <div className="hint">{t('sanitize.rules_hint')}</div>
        </div>
      </Card>

      <Card
        title={<span>{t('sanitize.model_title')}</span>}
        extra={
          <Button
            variant="secondary"
            size="sm"
            onClick={() => void handleFetchModel()}
            loading={fetchingModel}
            disabled={disabled || loading}
          >
            {t('sanitize.model_fetch')}
          </Button>
        }
      >
        <div className={styles.modelStatus}>
          <span className={modelStatus?.installed ? `${styles.badge} ${styles.badgeOk}` : styles.badge}>
            {modelStatus?.installed ? t('sanitize.model_installed') : t('sanitize.model_missing')}
          </span>
          <span className={styles.mono}>{modelStatus?.name ?? 'astrlink-guard'}</span>
          <span className={styles.mono}>{formatSize(modelStatus?.size ?? 0)}</span>
          {modelStatus?.loaded ? <span className={styles.badge}>{t('sanitize.model_loaded')}</span> : null}
        </div>
        <div className="hint">{t('sanitize.model_note')}</div>
      </Card>
    </div>
  );
}
