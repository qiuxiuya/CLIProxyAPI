import { describe, expect, it } from 'vitest';
import {
  OPENCODE_SESSION_HEADER,
  createOpencodeSessionId,
  ensureOpencodeSessionHeader,
  isOpencodeInferenceUrl,
} from './utils';

describe('isOpencodeInferenceUrl', () => {
  it('matches opencode inference and zen endpoints', () => {
    expect(isOpencodeInferenceUrl('https://opencode.ai/inference/go/openai/v1/chat/completions')).toBe(true);
    expect(isOpencodeInferenceUrl('https://opencode.ai/inference/go/anthropic/v1/messages')).toBe(true);
    expect(isOpencodeInferenceUrl('https://opencode.ai/zen/go/v1/chat/completions')).toBe(true);
  });

  it('ignores other hosts and opencode.ai non-inference paths', () => {
    expect(isOpencodeInferenceUrl('https://api.openai.com/v1/chat/completions')).toBe(false);
    expect(isOpencodeInferenceUrl('https://opencode.ai/docs/console/go/')).toBe(false);
    expect(isOpencodeInferenceUrl('not a url')).toBe(false);
  });
});

describe('ensureOpencodeSessionHeader', () => {
  const sessionId = 'ses_test123';

  it('injects a session header for opencode inference requests', () => {
    const headers = ensureOpencodeSessionHeader(
      'https://opencode.ai/inference/go/openai/v1/chat/completions',
      { Authorization: 'Bearer oc_sk_test' },
      sessionId
    );

    expect(headers).toEqual({
      Authorization: 'Bearer oc_sk_test',
      [OPENCODE_SESSION_HEADER]: sessionId,
    });
  });

  it('respects an existing session header regardless of case', () => {
    const headers = ensureOpencodeSessionHeader(
      'https://opencode.ai/inference/go/openai/v1/chat/completions',
      { 'X-OpenCode-Session': 'ses_user' },
      sessionId
    );

    expect(headers['X-OpenCode-Session']).toBe('ses_user');
    expect(headers[OPENCODE_SESSION_HEADER]).toBeUndefined();
  });

  it('does not modify headers for other providers', () => {
    const original = { Authorization: 'Bearer sk-test' };
    const headers = ensureOpencodeSessionHeader(
      'https://api.openai.com/v1/chat/completions',
      original,
      sessionId
    );

    expect(headers).toBe(original);
  });
});

describe('createOpencodeSessionId', () => {
  it('creates a stable-prefix session id', () => {
    const first = createOpencodeSessionId();
    const second = createOpencodeSessionId();

    expect(first).toMatch(/^ses_[a-z0-9]+$/);
    expect(first).not.toBe(second);
  });
});
