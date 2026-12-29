import { describe, expect, it } from 'vitest';
import { applyPrivacyConfigToYaml, getVisualConfigValidationErrors, parsePrivacyConfig } from './useVisualConfig';
import { DEFAULT_VISUAL_VALUES } from '@/types/visualConfig';

describe('privacy config', () => {
  it('parses privacy YAML values', () => {
    expect(parsePrivacyConfig({ enabled: true, 'allow-degraded': true, restore: true, 'max-bytes': 4096, concurrency: 3, 'timeout-ms': 900, keywords: ['alpha', 'beta'] })).toEqual({
      enabled: true, allowDegraded: true, restore: true, maxBytes: '4096', concurrency: '3', timeoutMs: '900', modelDir: '', keywordsText: 'alpha\nbeta',
    });
  });
  it('writes privacy values and validates numeric fields', () => {
    const yaml = applyPrivacyConfigToYaml('privacy:\n  enabled: false\n', { ...DEFAULT_VISUAL_VALUES.privacy, enabled: true, allowDegraded: true, restore: true, maxBytes: '4096', concurrency: '3', timeoutMs: '900', modelDir: './cache', keywordsText: 'alpha, beta' });
    expect(yaml).toContain('enabled: true');
    expect(yaml).toContain('allow-degraded: true');
    expect(yaml).toContain('restore: true');
    expect(yaml).toContain('max-bytes: 4096');
    expect(yaml).toContain('keywords:');
    expect(yaml).toContain('- alpha');
    expect(yaml).toContain('- beta');
    expect(getVisualConfigValidationErrors({ ...DEFAULT_VISUAL_VALUES, privacy: { ...DEFAULT_VISUAL_VALUES.privacy, maxBytes: 'bad', concurrency: '-1', timeoutMs: '0' } })).toMatchObject({ 'privacy.maxBytes': 'non_negative_integer', 'privacy.concurrency': 'non_negative_integer' });
  });
});
