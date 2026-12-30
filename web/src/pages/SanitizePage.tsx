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
  type SanitizeRule,
  type SanitizeSettings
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

  useEffect(() => {
    void loadSettings();
  }, [loadSettings]);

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
