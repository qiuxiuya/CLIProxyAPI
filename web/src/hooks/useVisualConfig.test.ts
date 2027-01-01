import { act, createElement, useEffect } from 'react';
import { create, type ReactTestRenderer } from 'react-test-renderer';
import { describe, expect, it } from 'vitest';
import { parse as parseYaml } from 'yaml';
import { useVisualConfig } from './useVisualConfig';

type HookResult = ReturnType<typeof useVisualConfig>;

type ParsedConfig = {
  access?: { 'api-keys'?: string[] };
  observability?: { logs?: { debug?: boolean } };
  routing?: { retry?: { 'request-retry'?: number } };
  server?: { host?: string };
  requests?: { 'proxy-url'?: string };
  debug?: boolean;
  'api-keys'?: string[];
};

const mountHook = (): {
  getCurrent: () => HookResult;
  load: (yaml: string) => ReturnType<HookResult['loadVisualValuesFromYaml']>;
  setValues: (values: Partial<HookResult['visualValues']>) => void;
  apply: (yaml: string) => string;
  unmount: () => void;
} => {
  let hook: HookResult | null = null;
  let renderer: ReactTestRenderer | null = null;

  function HookHarness() {
    const current = useVisualConfig();
    useEffect(() => {
      hook = current;
    });
    return null;
  }

  act(() => {
    renderer = create(createElement(HookHarness));
  });

  return {
    getCurrent: () => {
      if (!hook) throw new Error('Failed to mount useVisualConfig test harness');
      return hook;
    },
    load: (yaml: string) => {
      let result: ReturnType<HookResult['loadVisualValuesFromYaml']> | undefined;
      act(() => {
        result = hook!.loadVisualValuesFromYaml(yaml);
      });
      return result!;
    },
    setValues: (values: Partial<HookResult['visualValues']>) => {
      act(() => {
        hook!.setVisualValues(values);
      });
    },
    apply: (yaml: string) => {
      let updated = '';
      act(() => {
        updated = hook!.applyVisualChangesToYaml(yaml);
      });
      return updated;
    },
    unmount: () => {
      const mounted = renderer;
      if (!mounted) return;
      act(() => {
        mounted.unmount();
      });
    },
  };
};

const V8_CONFIG = `config-version: 8
server:
  host: "127.0.0.1"
  port: 8318
  tls:
    enable: true
    cert: "/certs/server.crt"
    key: "/certs/server.key"
management:
  allow-remote: true
  secret-key: "hashed-secret"
access:
  api-keys:
    - "sk-first"
    - "sk-second"
oauth:
  auth-dir: "/data/auth"
  auth-auto-refresh-workers: 4
  providers:
    aistudio:
      ws-auth: true
    antigravity:
      signature-cache-enabled: false
      signature-bypass-strict: true
      antigravity-credits: false
routing:
  strategy: fill-first
  force-model-prefix: true
  retry:
    request-retry: 5
    max-retry-credentials: 3
    max-retry-interval: 12
  cooldown:
    disable-cooling: true
requests:
  proxy-url: "socks5://proxy.local:1080"
  passthrough-headers: true
  nonstream-keepalive-interval: 15
  streaming:
    keepalive-seconds: 20
    bootstrap-retries: 2
observability:
  logs:
    debug: true
    logging-to-file: true
    logs-max-total-size-mb: 64
    error-logs-max-files: 7
  usage:
    usage-statistics-enabled: true
    redis-usage-queue-retention-seconds: 120
multimedia:
  disable-image-generation: chat
client:
  codex:
    enable-apply-patch: true
`;

describe('useVisualConfig v8 layout support', () => {
  it('loads grouped v8 fields into visual values', () => {
    const harness = mountHook();
    try {
      const result = harness.load(V8_CONFIG);
      expect(result.ok).toBe(true);
      const values = harness.getCurrent().visualValues;
      expect(values.host).toBe('127.0.0.1');
      expect(values.port).toBe('8318');
      expect(values.tlsEnable).toBe(true);
      expect(values.tlsCert).toBe('/certs/server.crt');
      expect(values.tlsKey).toBe('/certs/server.key');
      expect(values.rmAllowRemote).toBe(true);
      expect(values.rmSecretKey).toBe('hashed-secret');
      expect(values.apiKeysText).toBe('sk-first\nsk-second');
      expect(values.authDir).toBe('/data/auth');
      expect(values.authAutoRefreshWorkers).toBe('4');
      expect(values.wsAuth).toBe(true);
      expect(values.antigravitySignatureCacheEnabled).toBe(false);
      expect(values.antigravitySignatureBypassStrict).toBe(true);
      expect(values.quotaAntigravityCredits).toBe(false);
      expect(values.routingStrategy).toBe('fill-first');
      expect(values.forceModelPrefix).toBe(true);
      expect(values.requestRetry).toBe('5');
      expect(values.maxRetryCredentials).toBe('3');
      expect(values.maxRetryInterval).toBe('12');
      expect(values.disableCooling).toBe(true);
      expect(values.proxyUrl).toBe('socks5://proxy.local:1080');
      expect(values.passthroughHeaders).toBe(true);
      expect(values.streaming.keepaliveSeconds).toBe('20');
      expect(values.streaming.bootstrapRetries).toBe('2');
      expect(values.streaming.nonstreamKeepaliveInterval).toBe('15');
      expect(values.debug).toBe(true);
      expect(values.loggingToFile).toBe(true);
      expect(values.logsMaxTotalSizeMb).toBe('64');
      expect(values.errorLogsMaxFiles).toBe('7');
      expect(values.usageStatisticsEnabled).toBe(true);
      expect(values.redisUsageQueueRetentionSeconds).toBe('120');
      expect(values.disableImageGeneration).toBe('chat');
    } finally {
      harness.unmount();
    }
  });

  it('still loads legacy flat fields', () => {
    const legacy = `host: "0.0.0.0"
port: 9000
api-keys:
  - "legacy-key"
debug: true
request-retry: 3
proxy-url: "http://legacy.proxy"
streaming:
  keepalive-seconds: 30
`;
    const harness = mountHook();
    try {
      expect(harness.load(legacy).ok).toBe(true);
      const values = harness.getCurrent().visualValues;
      expect(values.host).toBe('0.0.0.0');
      expect(values.port).toBe('9000');
      expect(values.apiKeysText).toBe('legacy-key');
      expect(values.debug).toBe(true);
      expect(values.requestRetry).toBe('3');
      expect(values.proxyUrl).toBe('http://legacy.proxy');
      expect(values.streaming.keepaliveSeconds).toBe('30');
    } finally {
      harness.unmount();
    }
  });

  it('writes edits back to the existing v8 paths without creating legacy roots', () => {
    const harness = mountHook();
    try {
      harness.load(V8_CONFIG);
      harness.setValues({
        apiKeysText: 'sk-first\nsk-third',
        debug: false,
        requestRetry: '7',
        host: '0.0.0.0',
        proxyUrl: 'http://new.proxy',
      });
      const updated = harness.apply(V8_CONFIG);
      const parsed = parseYaml(updated) as ParsedConfig;

      expect(parsed.access?.['api-keys']).toEqual(['sk-first', 'sk-third']);
      expect(parsed.observability?.logs?.debug).toBe(false);
      expect(parsed.routing?.retry?.['request-retry']).toBe(7);
      expect(parsed.server?.host).toBe('0.0.0.0');
      expect(parsed.requests?.['proxy-url']).toBe('http://new.proxy');

      // No legacy flat roots are introduced into a v8 document.
      for (const legacyKey of ['host', 'debug', 'api-keys', 'request-retry', 'proxy-url']) {
        expect(parsed).not.toHaveProperty(legacyKey);
      }
    } finally {
      harness.unmount();
    }
  });

  it('drops access.api-keys and the empty access section when all keys are removed', () => {
    const harness = mountHook();
    try {
      harness.load(V8_CONFIG);
      harness.setValues({ apiKeysText: '' });
      const updated = harness.apply(V8_CONFIG);
      const parsed = parseYaml(updated) as ParsedConfig;
      expect(parsed).not.toHaveProperty('access');
    } finally {
      harness.unmount();
    }
  });

  it('keeps legacy client api-keys at the root for legacy documents', () => {
    const legacy = `api-keys:
  - "legacy-key"
debug: false
`;
    const harness = mountHook();
    try {
      harness.load(legacy);
      harness.setValues({
        apiKeysText: 'legacy-key\nlegacy-second',
        debug: true,
      });
      const updated = harness.apply(legacy);
      const parsed = parseYaml(updated) as ParsedConfig;
      expect(parsed['api-keys']).toEqual(['legacy-key', 'legacy-second']);
      expect(parsed.debug).toBe(true);
      expect(parsed).not.toHaveProperty('access');
      expect(parsed).not.toHaveProperty('observability');
    } finally {
      harness.unmount();
    }
  });

  it('does not treat grouped provider credentials as client api-keys', () => {
    const grouped = `api-keys:
  codex:
    - name: production
      keys:
        - api-key: provider-key
`;
    const harness = mountHook();
    try {
      expect(harness.load(grouped).ok).toBe(true);
      expect(harness.getCurrent().visualValues.apiKeysText).toBe('');
    } finally {
      harness.unmount();
    }
  });
});
