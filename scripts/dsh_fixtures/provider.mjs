// Scripted provider for dsh's real headless Agent loop. Never calls a model.
import { createRequire } from 'node:module';
import { pathToFileURL } from 'node:url';

const require = createRequire(process.env.OWNLINE_TEST_DSH);
const { LlmAdapter } = await import(pathToFileURL(require.resolve('@deepseek-ai/dsh-llm')));
export const name = 'ownline-offline-provider';
export const inject = ['llm'];

const steps = [
  ['skill', { name: 'ownline-local' }],
  ['mcp__ownline__doctor', {}],
  ['mcp__ownline__status', {}],
  ['mcp__ownline__plan_intent', { intent: '电脑已能用，只给 iPhone 接入已有线路，不新购服务器' }],
  ['mcp__ownline__logs', { limit: 1 }],
];

class Fixture extends LlmAdapter {
  async *stream({ messages, tools }) {
    const results = messages.filter(m => m.role === 'tool');
    const next = steps[results.length];
    const ready = !results.some(m => m.isError) && (!next || tools.some(t => t.name === next[0]));
    const call = ready && next;
    const id = 'ownline-check-' + results.length;
    const block = call
      ? { type: 'tool-call', id, name: next[0], arguments: JSON.stringify(next[1]) }
      : { type: 'text', text: ready && results.length === steps.length ? 'OFFLINE_OK' : 'OFFLINE_ERROR' };
    yield { type: 'block-start', index: 0, blockType: block.type };
    yield call
      ? { type: 'tool-call-delta', id, name: block.name, index: 0, argumentsDelta: block.arguments }
      : { type: 'text-delta', index: 0, text: block.text };
    yield { type: 'block-end', index: 0, block };
    yield { type: 'usage', usage: { inputTokens: 1, outputTokens: 1 } };
    yield { type: 'finish', reason: { kind: call ? 'tool-calls' : 'stop' } };
  }
}

export function apply(ctx) {
  ctx.llm.registerAdapter(['ownline-offline'], new Fixture());
}
