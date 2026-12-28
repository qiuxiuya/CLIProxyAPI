import { useCallback, useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useNavigate } from 'react-router-dom';
import {
  AmpcodeSection,
  ClaudeSection,
  CodexSection,
  GeminiSection,
  OpenAISection,
  VertexSection,
  ProviderNav,
  useProviderRecentRequests,
} from '@/components/providers';
import { AddMenuButton } from '@/components/ui/AddMenuButton';
import { FilterTabs } from '@/components/ui/FilterTabs';
import iconAmp from '@/assets/icons/amp.svg';
import iconClaude from '@/assets/icons/claude.svg';
import iconCodex from '@/assets/icons/codex.svg';
import iconGemini from '@/assets/icons/gemini.svg';
import iconOpenaiDark from '@/assets/icons/openai-dark.svg';
import iconOpenaiLight from '@/assets/icons/openai-light.svg';
import iconVertex from '@/assets/icons/vertex.svg';
import {
  withDisableAllModelsRule,
  withoutDisableAllModelsRule,
} from '@/components/providers/utils';
import { usePageTransitionLayer } from '@/components/common/PageTransitionLayer';
import { useHeaderRefresh } from '@/hooks/useHeaderRefresh';
import { ampcodeApi, providersApi } from '@/services/api';
import { useAuthStore, useConfigStore, useNotificationStore, useThemeStore } from '@/stores';
import type { GeminiKeyConfig, OpenAIProviderConfig, ProviderKeyConfig } from '@/types';
import styles from './AiProvidersPage.module.scss';

type ProviderFilter = 'all' | 'gemini' | 'codex' | 'claude' | 'vertex' | 'ampcode' | 'openai';

export function AiProvidersPage() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const { showNotification, showConfirmation } = useNotificationStore();
  const resolvedTheme = useThemeStore((state) => state.resolvedTheme);
  const connectionStatus = useAuthStore((state) => state.connectionStatus);

  const config = useConfigStore((state) => state.config);
  const fetchConfig = useConfigStore((state) => state.fetchConfig);
  const updateConfigValue = useConfigStore((state) => state.updateConfigValue);
  const clearCache = useConfigStore((state) => state.clearCache);
  const isCacheValid = useConfigStore((state) => state.isCacheValid);

  const hasMounted = useRef(false);
  const [loading, setLoading] = useState(() => !isCacheValid());
  const [error, setError] = useState('');
  const [activeFilter, setActiveFilter] = useState<ProviderFilter>('all');

  const [geminiKeys, setGeminiKeys] = useState<GeminiKeyConfig[]>(
    () => config?.geminiApiKeys || []
  );
  const [codexConfigs, setCodexConfigs] = useState<ProviderKeyConfig[]>(
    () => config?.codexApiKeys || []
  );
  const [claudeConfigs, setClaudeConfigs] = useState<ProviderKeyConfig[]>(
    () => config?.claudeApiKeys || []
  );
  const [vertexConfigs, setVertexConfigs] = useState<ProviderKeyConfig[]>(
    () => config?.vertexApiKeys || []
  );
  const [openaiProviders, setOpenaiProviders] = useState<OpenAIProviderConfig[]>(
    () => config?.openaiCompatibility || []
  );

  const [configSwitchingKey, setConfigSwitchingKey] = useState<string | null>(null);

  const disableControls = connectionStatus !== 'connected';
  const isSwitching = Boolean(configSwitchingKey);

  const pageTransitionLayer = usePageTransitionLayer();
  const isCurrentLayer = pageTransitionLayer ? pageTransitionLayer.status === 'current' : true;

  const { usageByProvider, loadRecentRequests, refreshRecentRequests } = useProviderRecentRequests({
    enabled: isCurrentLayer,
  });

  const getErrorMessage = (err: unknown) => {
    if (err instanceof Error) return err.message;
    if (typeof err === 'string') return err;
    return '';
  };

  const loadConfigs = useCallback(async () => {
    const hasValidCache = isCacheValid();
    if (!hasValidCache) {
      setLoading(true);
    }
    setError('');
    try {
      const [configResult, vertexResult, ampcodeResult, openaiResult] = await Promise.allSettled([
        fetchConfig(),
        providersApi.getVertexConfigs(),
        ampcodeApi.getAmpcode(),
        providersApi.getOpenAIProviders(),
      ]);

      if (configResult.status !== 'fulfilled') {
        throw configResult.reason;
      }

      const data = configResult.value;
      setGeminiKeys(data?.geminiApiKeys || []);
      setCodexConfigs(data?.codexApiKeys || []);
      setClaudeConfigs(data?.claudeApiKeys || []);
      setVertexConfigs(data?.vertexApiKeys || []);
      setOpenaiProviders(data?.openaiCompatibility || []);

      if (vertexResult.status === 'fulfilled') {
        setVertexConfigs(vertexResult.value || []);
        updateConfigValue('vertex-api-key', vertexResult.value || []);
        clearCache('vertex-api-key');
      }

      if (ampcodeResult.status === 'fulfilled') {
        updateConfigValue('ampcode', ampcodeResult.value);
        clearCache('ampcode');
      }

      if (openaiResult.status === 'fulfilled') {
        setOpenaiProviders(openaiResult.value || []);
        updateConfigValue('openai-compatibility', openaiResult.value || []);
        clearCache('openai-compatibility');
      }
    } catch (err: unknown) {
      const message = getErrorMessage(err) || t('notification.refresh_failed');
      setError(message);
    } finally {
      setLoading(false);
    }
  }, [clearCache, fetchConfig, isCacheValid, t, updateConfigValue]);

  useEffect(() => {
    if (hasMounted.current) return;
    hasMounted.current = true;
    loadConfigs();
  }, [loadConfigs]);

  useEffect(() => {
    if (!isCurrentLayer) return;
    void loadRecentRequests().catch(() => {});
  }, [isCurrentLayer, loadRecentRequests]);

  useEffect(() => {
    if (config?.geminiApiKeys) setGeminiKeys(config.geminiApiKeys);
    if (config?.codexApiKeys) setCodexConfigs(config.codexApiKeys);
    if (config?.claudeApiKeys) setClaudeConfigs(config.claudeApiKeys);
    if (config?.vertexApiKeys) setVertexConfigs(config.vertexApiKeys);
    if (config?.openaiCompatibility) setOpenaiProviders(config.openaiCompatibility);
  }, [
    config?.geminiApiKeys,
    config?.codexApiKeys,
    config?.claudeApiKeys,
    config?.vertexApiKeys,
    config?.openaiCompatibility,
  ]);

  const handleRecentRequestsRefresh = useCallback(async () => {
    await refreshRecentRequests();
  }, [refreshRecentRequests]);

  useHeaderRefresh(handleRecentRequestsRefresh, isCurrentLayer);

  const openEditor = useCallback(
    (path: string) => {
      navigate(path, { state: { fromAiProviders: true } });
    },
    [navigate]
  );

  const deleteGemini = async (index: number) => {
    const entry = geminiKeys[index];
    if (!entry) return;
    showConfirmation({
      title: t('ai_providers.gemini_delete_title', { defaultValue: 'Delete Gemini Key' }),
      message: t('ai_providers.gemini_delete_confirm'),
      variant: 'danger',
      confirmText: t('common.confirm'),
      onConfirm: async () => {
        try {
          await providersApi.deleteGeminiKey(entry.apiKey, entry.baseUrl);
          const next = geminiKeys.filter((_, idx) => idx !== index);
          setGeminiKeys(next);
          updateConfigValue('gemini-api-key', next);
          clearCache('gemini-api-key');
          showNotification(t('notification.gemini_key_deleted'), 'success');
        } catch (err: unknown) {
          const message = getErrorMessage(err);
          showNotification(`${t('notification.delete_failed')}: ${message}`, 'error');
        }
      },
    });
  };

  const setConfigEnabled = async (
    provider: 'gemini' | 'codex' | 'claude' | 'vertex',
    index: number,
    enabled: boolean
  ) => {
    if (provider === 'gemini') {
      const current = geminiKeys[index];
      if (!current) return;

      const switchingKey = `${provider}:${current.apiKey}`;
      setConfigSwitchingKey(switchingKey);

      const previousList = geminiKeys;
      const nextExcluded = enabled
        ? withoutDisableAllModelsRule(current.excludedModels)
        : withDisableAllModelsRule(current.excludedModels);
      const nextItem: GeminiKeyConfig = { ...current, excludedModels: nextExcluded };
      const nextList = previousList.map((item, idx) => (idx === index ? nextItem : item));

      setGeminiKeys(nextList);
      updateConfigValue('gemini-api-key', nextList);
      clearCache('gemini-api-key');

      try {
        await providersApi.saveGeminiKeys(nextList);
        showNotification(
          enabled ? t('notification.config_enabled') : t('notification.config_disabled'),
          'success'
        );
      } catch (err: unknown) {
        const message = getErrorMessage(err);
        setGeminiKeys(previousList);
        updateConfigValue('gemini-api-key', previousList);
        clearCache('gemini-api-key');
        showNotification(`${t('notification.update_failed')}: ${message}`, 'error');
      } finally {
        setConfigSwitchingKey(null);
      }
      return;
    }

    const source =
      provider === 'codex'
        ? codexConfigs
        : provider === 'claude'
          ? claudeConfigs
          : vertexConfigs;
    const current = source[index];
    if (!current) return;

    const switchingKey = `${provider}:${current.apiKey}`;
    setConfigSwitchingKey(switchingKey);

    const previousList = source;
    const nextExcluded = enabled
      ? withoutDisableAllModelsRule(current.excludedModels)
      : withDisableAllModelsRule(current.excludedModels);
    const nextItem: ProviderKeyConfig = { ...current, excludedModels: nextExcluded };
    const nextList = previousList.map((item, idx) => (idx === index ? nextItem : item));

    if (provider === 'codex') {
      setCodexConfigs(nextList);
      updateConfigValue('codex-api-key', nextList);
      clearCache('codex-api-key');
    } else if (provider === 'claude') {
      setClaudeConfigs(nextList);
      updateConfigValue('claude-api-key', nextList);
      clearCache('claude-api-key');
    } else {
      setVertexConfigs(nextList);
      updateConfigValue('vertex-api-key', nextList);
      clearCache('vertex-api-key');
    }

    try {
      if (provider === 'codex') {
        await providersApi.saveCodexConfigs(nextList);
      } else if (provider === 'claude') {
        await providersApi.saveClaudeConfigs(nextList);
      } else {
        await providersApi.saveVertexConfigs(nextList);
      }
      showNotification(
        enabled ? t('notification.config_enabled') : t('notification.config_disabled'),
        'success'
      );
    } catch (err: unknown) {
      const message = getErrorMessage(err);
      if (provider === 'codex') {
        setCodexConfigs(previousList);
        updateConfigValue('codex-api-key', previousList);
        clearCache('codex-api-key');
      } else if (provider === 'claude') {
        setClaudeConfigs(previousList);
        updateConfigValue('claude-api-key', previousList);
        clearCache('claude-api-key');
      } else {
        setVertexConfigs(previousList);
        updateConfigValue('vertex-api-key', previousList);
        clearCache('vertex-api-key');
      }
      showNotification(`${t('notification.update_failed')}: ${message}`, 'error');
    } finally {
      setConfigSwitchingKey(null);
    }
  };

  const setOpenAIProviderEnabled = async (index: number, enabled: boolean) => {
    const current = openaiProviders[index];
    if (!current) return;

    const switchingKey = `openai:${current.name}:${index}`;
    setConfigSwitchingKey(switchingKey);

    const previousList = openaiProviders;
    const nextItem: OpenAIProviderConfig = { ...current, disabled: !enabled };
    const nextList = previousList.map((item, idx) => (idx === index ? nextItem : item));

    setOpenaiProviders(nextList);
    updateConfigValue('openai-compatibility', nextList);
    clearCache('openai-compatibility');

    try {
      await providersApi.updateOpenAIProviderDisabled(index, !enabled);
      showNotification(
        enabled ? t('notification.config_enabled') : t('notification.config_disabled'),
        'success'
      );
    } catch (err: unknown) {
      const message = getErrorMessage(err);
      setOpenaiProviders(previousList);
      updateConfigValue('openai-compatibility', previousList);
      clearCache('openai-compatibility');
      showNotification(`${t('notification.update_failed')}: ${message}`, 'error');
    } finally {
      setConfigSwitchingKey(null);
    }
  };

  const deleteProviderEntry = async (type: 'codex' | 'claude', index: number) => {
    const source = type === 'codex' ? codexConfigs : claudeConfigs;
    const entry = source[index];
    if (!entry) return;
    showConfirmation({
      title: t(`ai_providers.${type}_delete_title`, { defaultValue: `Delete ${type === 'codex' ? 'Codex' : 'Claude'} Config` }),
      message: t(`ai_providers.${type}_delete_confirm`),
      variant: 'danger',
      confirmText: t('common.confirm'),
      onConfirm: async () => {
        try {
          if (type === 'codex') {
            await providersApi.deleteCodexConfig(entry.apiKey, entry.baseUrl);
            const next = codexConfigs.filter((_, idx) => idx !== index);
            setCodexConfigs(next);
            updateConfigValue('codex-api-key', next);
            clearCache('codex-api-key');
            showNotification(t('notification.codex_config_deleted'), 'success');
          } else {
            await providersApi.deleteClaudeConfig(entry.apiKey, entry.baseUrl);
            const next = claudeConfigs.filter((_, idx) => idx !== index);
            setClaudeConfigs(next);
            updateConfigValue('claude-api-key', next);
            clearCache('claude-api-key');
            showNotification(t('notification.claude_config_deleted'), 'success');
          }
        } catch (err: unknown) {
          const message = getErrorMessage(err);
          showNotification(`${t('notification.delete_failed')}: ${message}`, 'error');
        }
      },
    });
  };

  const deleteVertex = async (index: number) => {
    const entry = vertexConfigs[index];
    if (!entry) return;
    showConfirmation({
      title: t('ai_providers.vertex_delete_title', { defaultValue: 'Delete Vertex Config' }),
      message: t('ai_providers.vertex_delete_confirm'),
      variant: 'danger',
      confirmText: t('common.confirm'),
      onConfirm: async () => {
        try {
          await providersApi.deleteVertexConfig(entry.apiKey, entry.baseUrl);
          const next = vertexConfigs.filter((_, idx) => idx !== index);
          setVertexConfigs(next);
          updateConfigValue('vertex-api-key', next);
          clearCache('vertex-api-key');
          showNotification(t('notification.vertex_config_deleted'), 'success');
        } catch (err: unknown) {
          const message = getErrorMessage(err);
          showNotification(`${t('notification.delete_failed')}: ${message}`, 'error');
        }
      },
    });
  };

  const deleteOpenai = async (index: number) => {
    const entry = openaiProviders[index];
    if (!entry) return;
    showConfirmation({
      title: t('ai_providers.openai_delete_title', { defaultValue: 'Delete OpenAI Provider' }),
      message: t('ai_providers.openai_delete_confirm'),
      variant: 'danger',
      confirmText: t('common.confirm'),
      onConfirm: async () => {
        try {
          await providersApi.deleteOpenAIProvider(entry.name);
          const next = openaiProviders.filter((_, idx) => idx !== index);
          setOpenaiProviders(next);
          updateConfigValue('openai-compatibility', next);
          clearCache('openai-compatibility');
          showNotification(t('notification.openai_provider_deleted'), 'success');
        } catch (err: unknown) {
          const message = getErrorMessage(err);
          showNotification(`${t('notification.delete_failed')}: ${message}`, 'error');
        }
      },
    });
  };

  const ampcodeConfigured = Boolean(
    config?.ampcode &&
      (config.ampcode.upstreamUrl ||
        config.ampcode.upstreamApiKey ||
        config.ampcode.modelMappings?.length ||
        config.ampcode.upstreamApiKeys?.length)
  );
  const openaiIcon = resolvedTheme === 'dark' ? iconOpenaiDark : iconOpenaiLight;
  const providerCounts: Record<Exclude<ProviderFilter, 'all'>, number> = {
    gemini: geminiKeys.length,
    codex: codexConfigs.length,
    claude: claudeConfigs.length,
    vertex: vertexConfigs.length,
    ampcode: ampcodeConfigured ? 1 : 0,
    openai: openaiProviders.length,
  };
  const totalProviderCount = Object.values(providerCounts).reduce((sum, count) => sum + count, 0);

  const allFilterTabs = [
    { id: 'all', label: t('ai_providers.provider_filter_all'), count: totalProviderCount },
    {
      id: 'gemini',
      label: t('ai_providers.provider_filter_gemini'),
      icon: iconGemini,
      count: providerCounts.gemini,
    },
    {
      id: 'codex',
      label: t('ai_providers.provider_filter_codex'),
      icon: iconCodex,
      count: providerCounts.codex,
    },
    {
      id: 'claude',
      label: t('ai_providers.provider_filter_claude'),
      icon: iconClaude,
      count: providerCounts.claude,
    },
    {
      id: 'vertex',
      label: t('ai_providers.provider_filter_vertex'),
      icon: iconVertex,
      count: providerCounts.vertex,
    },
    {
      id: 'ampcode',
      label: t('ai_providers.provider_filter_ampcode'),
      icon: iconAmp,
      count: providerCounts.ampcode,
    },
    {
      id: 'openai',
      label: t('ai_providers.provider_filter_openai'),
      icon: openaiIcon,
      count: providerCounts.openai,
    },
  ];
  const filterTabs = allFilterTabs;

  const addMenuItems = [
    {
      id: 'gemini',
      label: t('ai_providers.add_option_gemini'),
      icon: iconGemini,
      onSelect: () => openEditor('/ai-providers/gemini/new'),
    },
    {
      id: 'codex',
      label: t('ai_providers.add_option_codex'),
      icon: iconCodex,
      onSelect: () => openEditor('/ai-providers/codex/new'),
    },
    {
      id: 'claude',
      label: t('ai_providers.add_option_claude'),
      icon: iconClaude,
      onSelect: () => openEditor('/ai-providers/claude/new'),
    },
    {
      id: 'vertex',
      label: t('ai_providers.add_option_vertex'),
      icon: iconVertex,
      onSelect: () => openEditor('/ai-providers/vertex/new'),
    },
    {
      id: 'openai',
      label: t('ai_providers.add_option_openai'),
      icon: openaiIcon,
      onSelect: () => openEditor('/ai-providers/openai/new'),
    },
  ];

  const isProviderVisible = (id: Exclude<ProviderFilter, 'all'>) =>
    providerCounts[id] > 0 && (activeFilter === 'all' || activeFilter === id);

  return (
    <div className={styles.container}>
      <div className={styles.pageHeader}>
        <div className={styles.pageHeaderRow}>
          <h1 className={styles.pageTitle}>{t('ai_providers.title')}</h1>
          <AddMenuButton
            label={t('ai_providers.add_menu_label')}
            items={addMenuItems}
            disabled={disableControls || loading || isSwitching}
          />
        </div>
        <FilterTabs
          items={filterTabs}
          value={activeFilter}
          onChange={(value) => setActiveFilter(value as ProviderFilter)}
          ariaLabel={t('ai_providers.title')}
        />
      </div>
      <div className={styles.content}>
        {error && <div className="error-box">{error}</div>}

        {isProviderVisible('gemini') && (
          <div id="provider-gemini">
            <GeminiSection
              configs={geminiKeys}
              usageByProvider={usageByProvider}
              loading={loading}
              disableControls={disableControls}
              isSwitching={isSwitching}
              onAdd={() => openEditor('/ai-providers/gemini/new')}
              onEdit={(index) => openEditor(`/ai-providers/gemini/${index}`)}
              onDelete={deleteGemini}
              onToggle={(index, enabled) => void setConfigEnabled('gemini', index, enabled)}
              showAddButton={false}
            />
          </div>
        )}

        {isProviderVisible('codex') && (
          <div id="provider-codex">
            <CodexSection
              configs={codexConfigs}
              usageByProvider={usageByProvider}
              loading={loading}
              disableControls={disableControls}
              isSwitching={isSwitching}
              onAdd={() => openEditor('/ai-providers/codex/new')}
              onEdit={(index) => openEditor(`/ai-providers/codex/${index}`)}
              onDelete={(index) => void deleteProviderEntry('codex', index)}
              onToggle={(index, enabled) => void setConfigEnabled('codex', index, enabled)}
              showAddButton={false}
            />
          </div>
        )}

        {isProviderVisible('claude') && (
          <div id="provider-claude">
            <ClaudeSection
              configs={claudeConfigs}
              usageByProvider={usageByProvider}
              loading={loading}
              disableControls={disableControls}
              isSwitching={isSwitching}
              onAdd={() => openEditor('/ai-providers/claude/new')}
              onEdit={(index) => openEditor(`/ai-providers/claude/${index}`)}
              onDelete={(index) => void deleteProviderEntry('claude', index)}
              onToggle={(index, enabled) => void setConfigEnabled('claude', index, enabled)}
              showAddButton={false}
            />
          </div>
        )}

        {isProviderVisible('vertex') && (
          <div id="provider-vertex">
            <VertexSection
              configs={vertexConfigs}
              usageByProvider={usageByProvider}
              loading={loading}
              disableControls={disableControls}
              isSwitching={isSwitching}
              onAdd={() => openEditor('/ai-providers/vertex/new')}
              onEdit={(index) => openEditor(`/ai-providers/vertex/${index}`)}
              onDelete={deleteVertex}
              onToggle={(index, enabled) => void setConfigEnabled('vertex', index, enabled)}
              showAddButton={false}
            />
          </div>
        )}

        {isProviderVisible('ampcode') && (
          <div id="provider-ampcode">
            <AmpcodeSection
              config={config?.ampcode}
              loading={loading}
              disableControls={disableControls}
              isSwitching={isSwitching}
              onEdit={() => openEditor('/ai-providers/ampcode')}
            />
          </div>
        )}

        {isProviderVisible('openai') && (
          <div id="provider-openai">
            <OpenAISection
              configs={openaiProviders}
              usageByProvider={usageByProvider}
              loading={loading}
              disableControls={disableControls}
              isSwitching={isSwitching}
              resolvedTheme={resolvedTheme}
              onAdd={() => openEditor('/ai-providers/openai/new')}
              onEdit={(index) => openEditor(`/ai-providers/openai/${index}`)}
              onDelete={deleteOpenai}
              onToggle={(index, enabled) => void setOpenAIProviderEnabled(index, enabled)}
              showAddButton={false}
            />
          </div>
        )}
      </div>

      {activeFilter === 'all' && totalProviderCount > 0 && <ProviderNav />}
    </div>
  );
}
