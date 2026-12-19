#!/usr/bin/env node
// E2E mutation runs require the matching compose stack to be running first.
import path from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';

import { createHttpClient } from '@fssrepository/myscoutee-e2e/shared/http.mjs';
import { parseCommonArgs, runCollection } from '@fssrepository/myscoutee-e2e/shared/collection-runner.mjs';
import {
  assertAssets,
  assertAuthMe,
  assertChats,
  assertDemoUsers,
  assertEventList,
  assertEventPage,
  rememberFirstEvent
} from './lib/contracts.mjs';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const args = parseCommonArgs(process.argv.slice(2));
const baseUrl = process.env.E2E_SERVER_BASE_URL ?? 'https://127.0.0.1';
const mode = process.env.E2E_SERVER_MODE ?? 'contract';

// Functional requests share nginx's per-address 30 requests/s budget.
// Wait before HTTP timing starts and keep 429 responses visible.
const requestIntervalMs = 1000 / 30;
let nextRequestAt = 0;
async function headersForRequest(method, url, options) {
  const wait = nextRequestAt - performance.now();
  if (wait > 0) await delay(Math.ceil(wait));
  nextRequestAt = performance.now() + requestIntervalMs;
  return demoActorHeaders(method, url, options);
}

const ctx = {
  http: createHttpClient({
    baseUrl,
    headersForRequest,
    timeoutMs: Number(process.env.E2E_HTTP_TIMEOUT_MS ?? 15000)
  }),
  mode,
  vars: {
    adminUserId: process.env.E2E_ADMIN_USER_ID ?? 'admin-demo-ava',
    demoAdminUserId: process.env.E2E_DEMO_ADMIN_USER_ID ?? 'admin-demo-ava',
    operatorUserId: process.env.E2E_OPERATOR_USER_ID ?? 'operator@myscoutee.local',
    nonOperatorUserId: process.env.E2E_NON_OPERATOR_USER_ID ?? 'bf057de7c586eede7e84bdc7',
    e2eUserId: process.env.E2E_USER_ID ?? 'e2e-host',
    e2eSecondUserId: process.env.E2E_SECOND_USER_ID ?? 'e2e-member',
    runId: process.env.E2E_RUN_ID ?? `run-${Date.now()}`
  },
  defaultMaxMs: Number(process.env.E2E_DEFAULT_MAX_MS ?? 2500),
  resolveRequirement
};

if (!args.listOnly && shouldResetE2eDatabase(mode)) {
  const hooks = await import('./hooks/e2e-db.mjs');
  await hooks.resetE2eDatabase(ctx);
}

function shouldResetE2eDatabase(currentMode) {
  return (currentMode === 'e2e' || currentMode === 'stress')
    && process.env.E2E_SKIP_E2E_RESET !== 'true';
}

async function resolveRequirement(requirement) {
  if (requirement === 'demoUser') {
    await ensureDemoUser();
    return;
  }
  if (requirement === 'userProfile') {
    await ensureUserProfile();
    return;
  }
  if (requirement === 'event') {
    await ensureEvent(false);
    return;
  }
  if (requirement === 'subEvent') {
    await ensureEvent(true);
    if (!ctx.vars.subEventId) {
      throw new Error('No demo event with a sub-event definition was found for subEvent requirement');
    }
    return;
  }
  if (requirement === 'asset') {
    await ensureAsset();
    return;
  }
  if (requirement === 'chat') {
    await ensureChat();
    return;
  }
  throw new Error(`Unknown server e2e requirement: ${requirement}`);
}

async function ensureUserProfile() {
  if (ctx.vars.userProfileLoaded) {
    return;
  }
  await ensureDemoUser();
  const result = await ctx.http.get('/api/auth/me', {
    params: { userId: ctx.vars.userId },
    headers: demoHeaders()
  });
  assertAuthMe(result.data, ctx);
  ctx.vars.userProfileLoaded = 'true';
}

async function ensureEvent(requireSubEvent = false) {
  if (ctx.vars.eventId && (!requireSubEvent || ctx.vars.subEventId)) {
    return;
  }
  await ensureDemoUser();
  const candidates = candidateDemoUserIds();
  for (const userId of candidates) {
    delete ctx.vars.eventId;
    delete ctx.vars.ownerId;
    delete ctx.vars.subEventId;
    const result = await ctx.http.post('/api/activities/events/explore', {
      headers: demoHeaders(),
      json: {
        userId,
        limit: 100
      }
    });
    if (Array.isArray(result.data)) {
      assertEventList(result.data, ctx, 'event requirement');
    } else {
      assertEventPage(result.data, ctx, 'event requirement');
    }
    if (requireSubEvent && !ctx.vars.subEventId) {
      await rememberEventWithSubEventDefinition(userId, eventItems(result.data));
    }
    if (ctx.vars.eventId && (!requireSubEvent || ctx.vars.subEventId)) {
      ctx.vars.userId = userId;
      return;
    }
    if (requireSubEvent) {
      delete ctx.vars.eventId;
      delete ctx.vars.ownerId;
      delete ctx.vars.subEventId;
      const fullList = await ctx.http.get('/api/activities/events', {
        params: { userId, limit: 12 },
        headers: demoHeaders()
      });
      if (Array.isArray(fullList.data)) {
        assertEventList(fullList.data, ctx, 'event requirement full list');
      } else {
        assertEventPage(fullList.data, ctx, 'event requirement full list');
      }
      if (!ctx.vars.subEventId) {
        await rememberEventWithSubEventDefinition(userId, eventItems(fullList.data));
      }
      if (ctx.vars.eventId && ctx.vars.subEventId) {
        ctx.vars.userId = userId;
        return;
      }
    }
  }
  throw new Error(requireSubEvent
    ? 'No demo event with a sub-event definition was found for subEvent requirement'
    : 'No demo event was found for event requirement');
}

function eventItems(value) {
  if (Array.isArray(value)) {
    return value;
  }
  return Array.isArray(value?.records) ? value.records : (Array.isArray(value?.items) ? value.items : []);
}

async function rememberEventWithSubEventDefinition(userId, events) {
  for (const event of events) {
    if (!event?.id) {
      continue;
    }
    const result = await ctx.http.get('/api/activities/events/detail', {
      params: { userId, eventId: event.id },
      headers: demoHeaders()
    });
    const subEvent = Array.isArray(result.data?.subEvents) && result.data.subEvents.length > 0
      ? result.data.subEvents[0]
      : (Array.isArray(result.data?.subEventDefinitions) ? result.data.subEventDefinitions[0] : null);
    if (subEvent?.id) {
      ctx.vars.eventId = event.id;
      ctx.vars.ownerId = event.id;
      ctx.vars.subEventId = subEvent.id;
      return;
    }
  }
}

async function ensureAsset() {
  if (ctx.vars.assetId) {
    return;
  }
  await ensureDemoUser({ preserveSelectedUser: true });
  const result = await ctx.http.get('/api/assets', {
    params: { userId: ctx.vars.userId },
    headers: demoHeaders()
  });
  assertAssets(result.data, ctx, 'asset requirement');
}

async function ensureChat() {
  if (ctx.vars.chatId && ctx.vars.chatUserId && ctx.vars.chatUserId === ctx.vars.userId) {
    return;
  }
  await ensureDemoUser({ preserveSelectedUser: true });
  for (const userId of candidateDemoUserIds()) {
    delete ctx.vars.chatId;
    delete ctx.vars.chatUserId;
    const result = await ctx.http.get('/api/activities/chats', {
      params: { userId },
      headers: demoHeaders()
    });
    assertChats(result.data, ctx, 'chat requirement');
    if (ctx.vars.chatId) {
      ctx.vars.userId = userId;
      ctx.vars.chatUserId = userId;
      return;
    }
  }
  throw new Error('No chat was available for chat requirement');
}

async function ensureDemoUser(options = {}) {
  if (ctx.vars.userId && Array.isArray(ctx.vars.demoUsers) && ctx.vars.demoUsers.length > 0) {
    return;
  }
  const existingUserId = ctx.vars.userId;
  const result = await ctx.http.get('/api/auth/demo-users', {
    params: { limit: '64' },
    headers: demoHeaders(),
    timeoutMs: 15000
  });
  assertDemoUsers(result.data, ctx);
  if (options.preserveSelectedUser && existingUserId) {
    ctx.vars.userId = existingUserId;
  }
}

// The demo filter authenticates the selected actor independently of the payload.
// Preserve explicit identities, session probes and anonymous requests.
function demoActorHeaders(_method, url, { headers, json }) {
  if (headers?.['X-App-Session-Kind'] !== 'demo'
      || headers['X-Demo-User-Id'] || headers['X-App-Session-Id']) return {};
  const target = new URL(url);
  if (target.origin !== new URL(baseUrl).origin) return {};
  const actor = target.searchParams.get('adminUserId') ?? target.searchParams.get('userId')
    ?? json?.adminUserId ?? json?.userId ?? json?.actorUserId ?? json?.activeUserId;
  return actor ? { 'X-Demo-User-Id': actor } : {};
}

function demoHeaders() {
  return {
    'X-App-Session-Kind': 'demo'
  };
}

function candidateDemoUserIds() {
  const users = Array.isArray(ctx.vars.demoUsers) ? ctx.vars.demoUsers : [];
  const envPreferred = `${process.env.E2E_DEMO_USER_ID ?? ''}`.trim();
  return [
    envPreferred,
    // Mutation cases may leave a temporary, logged-out profile in userId.
    users.find(user => user.id === ctx.vars.userId)?.id,
    ...users
      .filter(user => !user.deletedAtIso && user.profileStatus !== 'deleted')
      .map(user => user.id)
  ].map(value => `${value ?? ''}`.trim()).filter((value, index, values) => value && values.indexOf(value) === index);
}

const summary = await runCollection({
  rootDir: __dirname,
  ctx,
  ...args,
  artifactsDir: path.join(__dirname, '..', '..', '..', '..', '.e2e-artifacts', 'functional', 'backend')
});

console.log(`\nserver e2e: ${summary.passed} passed, ${summary.failed} failed, ${summary.skipped} skipped, ${summary.total} selected`);
process.exitCode = summary.failed > 0 ? 1 : 0;
