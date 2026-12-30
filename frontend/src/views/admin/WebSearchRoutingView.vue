<template>
  <AppLayout>
    <div class="mx-auto max-w-5xl space-y-6">
      <!-- Top Summary Banner -->
      <div class="card overflow-hidden">
        <div
          class="flex flex-wrap items-center justify-between gap-4 border-b border-gray-100 px-6 py-4 dark:border-dark-700"
        >
          <div class="flex items-center gap-3">
            <h1 class="text-lg font-semibold text-gray-900 dark:text-white">
              联网搜索路由
            </h1>
            <span
              class="inline-flex items-center rounded-full px-2.5 py-0.5 text-xs font-medium"
              :class="
                config.enabled && activeDefaultProvider
                  ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300'
                  : 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-300'
              "
            >
              {{ config.enabled ? '已启用' : '未启用' }}
            </span>
          </div>

          <div class="flex items-center gap-3">
            <div class="flex items-center gap-2">
              <span class="text-xs text-gray-500 dark:text-gray-400">总开关</span>
              <Toggle v-model="config.enabled" />
            </div>
            <button
              type="button"
              class="btn btn-secondary btn-sm"
              :disabled="loading"
              @click="loadConfig"
            >
              刷新
            </button>
            <button
              type="button"
              class="btn btn-secondary btn-sm"
              :disabled="loading || !config.enabled || config.providers.length === 0"
              @click="openTestDialog('')"
            >
              测试默认路由
            </button>
            <button
              type="button"
              class="btn btn-primary btn-sm"
              :disabled="loading || saving"
              @click="saveConfig"
            >
              {{ saving ? '保存中…' : '保存配置' }}
            </button>
          </div>
        </div>

        <div class="grid gap-4 p-6 md:grid-cols-3">
          <div class="rounded-xl border border-gray-200 bg-gray-50/70 p-4 dark:border-dark-600 dark:bg-dark-800/60">
            <div class="text-xs font-medium text-gray-500 dark:text-gray-400">
              当前默认首选厂商
            </div>
            <div class="mt-2 flex items-center gap-2">
              <span
                class="text-base font-semibold"
                :class="
                  activeDefaultProvider
                    ? 'text-primary-600 dark:text-primary-400'
                    : 'text-amber-600 dark:text-amber-400'
                "
              >
                {{ activeDefaultProvider ? providerLabel(activeDefaultProvider) : '未配置' }}
              </span>
              <span
                v-if="activeDefaultProvider"
                class="rounded bg-primary-50 px-1.5 py-0.5 font-mono text-[11px] text-primary-700 dark:bg-primary-900/30 dark:text-primary-300"
              >
                {{ activeDefaultProvider }}
              </span>
            </div>
          </div>

          <div class="rounded-xl border border-gray-200 bg-gray-50/70 p-4 dark:border-dark-600 dark:bg-dark-800/60 md:col-span-2">
            <div class="text-xs font-medium text-gray-500 dark:text-gray-400">
              故障转移顺序链
            </div>
            <div class="mt-2 flex flex-wrap items-center gap-2 text-xs">
              <template v-if="orderedChain.length > 0">
                <template v-for="(item, idx) in orderedChain" :key="item.type">
                  <span
                    class="inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 font-medium"
                    :class="
                      idx === 0
                        ? 'border-primary-300 bg-primary-50 text-primary-700 dark:border-primary-700 dark:bg-primary-900/30 dark:text-primary-300'
                        : item.api_key_configured || item.api_key
                          ? 'border-gray-200 bg-white text-gray-700 dark:border-dark-600 dark:bg-dark-700 dark:text-gray-200'
                          : 'border-dashed border-gray-300 bg-transparent text-gray-400 dark:border-dark-600'
                    "
                  >
                    <span class="font-mono text-[11px] opacity-70">#{{ idx + 1 }}</span>
                    <span>{{ providerLabel(item.type) }}</span>
                    <span v-if="idx === 0" class="text-[10px] font-semibold">默认</span>
                    <span
                      v-else-if="!(item.api_key_configured || item.api_key)"
                      class="text-[10px]"
                    >
                      无Key
                    </span>
                  </span>
                  <span
                    v-if="idx < orderedChain.length - 1"
                    class="text-gray-400 dark:text-gray-500"
                  >
                    →
                  </span>
                </template>
              </template>
              <span v-else class="text-gray-400">暂无厂商</span>
            </div>
          </div>
        </div>

        <div
          class="flex flex-wrap items-center justify-between gap-2 border-t border-gray-100 bg-gray-50/50 px-6 py-2.5 text-xs text-gray-500 dark:border-dark-700 dark:bg-dark-800/40 dark:text-gray-400"
        >
          <div>
            统一调用端点：<code class="rounded bg-white px-1.5 py-0.5 font-mono text-gray-700 dark:bg-dark-700 dark:text-gray-200">POST /v1/web_search</code>
          </div>
          <div>全分组 sk-... Key 通用，按调用用户余额计费</div>
        </div>
      </div>

      <!-- Provider Pool -->
      <div class="card">
        <div
          class="flex items-center justify-between border-b border-gray-100 px-6 py-4 dark:border-dark-700"
        >
          <h2 class="text-base font-semibold text-gray-900 dark:text-white">
            搜索厂商池
          </h2>
          <button
            type="button"
            class="btn btn-secondary btn-sm"
            :disabled="loading"
            @click="addProvider"
          >
            + 添加厂商
          </button>
        </div>

        <div v-if="loading" class="p-8 text-center text-sm text-gray-400">
          加载中…
        </div>

        <div v-else class="space-y-3 p-6">
          <div
            v-if="config.providers.length === 0"
            class="rounded-xl border border-dashed border-gray-300 p-8 text-center text-sm text-gray-400 dark:border-dark-600"
          >
            暂无搜索厂商，请点击右上角「+ 添加厂商」。
          </div>

          <div
            v-for="(provider, pIdx) in config.providers"
            :key="`${provider.type}-${pIdx}`"
            class="rounded-xl border transition-colors"
            :class="
              isDefault(provider.type)
                ? 'border-primary-300 bg-primary-50/20 dark:border-primary-700/70 dark:bg-primary-900/10'
                : 'border-gray-200 dark:border-dark-600'
            "
          >
            <!-- Row Header -->
            <div class="flex flex-wrap items-center justify-between gap-3 px-4 py-3">
              <div class="flex flex-wrap items-center gap-2.5">
                <span class="w-6 text-center font-mono text-xs text-gray-400">
                  #{{ pIdx + 1 }}
                </span>

                <Select
                  v-model="provider.type"
                  :options="PROVIDER_OPTIONS"
                  class="w-40"
                  @update:model-value="onProviderTypeChange(pIdx)"
                />

                <span
                  v-if="isDefault(provider.type)"
                  class="inline-flex items-center rounded-full bg-primary-100 px-2.5 py-0.5 text-xs font-medium text-primary-700 dark:bg-primary-900/40 dark:text-primary-300"
                >
                  默认首选
                </span>
                <button
                  v-else
                  type="button"
                  class="rounded-full border border-gray-200 px-2.5 py-0.5 text-xs text-gray-600 hover:border-primary-400 hover:text-primary-600 dark:border-dark-600 dark:text-gray-300 dark:hover:border-primary-500 dark:hover:text-primary-300"
                  @click="setDefaultProvider(provider.type)"
                >
                  设为默认首选
                </button>

                <span
                  class="inline-flex items-center rounded-full px-2 py-0.5 text-[11px]"
                  :class="
                    provider.api_key_configured || provider.api_key
                      ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300'
                      : 'bg-amber-50 text-amber-700 dark:bg-amber-900/30 dark:text-amber-300'
                  "
                >
                  {{ provider.api_key_configured || provider.api_key ? 'Key 已配置' : '未填 Key' }}
                </span>

                <span class="text-xs text-gray-400">
                  {{ provider.quota_used ?? 0 }} /
                  {{ provider.quota_limit != null && provider.quota_limit > 0 ? provider.quota_limit : '∞' }}
                </span>
              </div>

              <div class="flex items-center gap-1.5">
                <button
                  type="button"
                  class="rounded p-1 text-xs text-gray-500 hover:bg-gray-100 disabled:opacity-30 dark:hover:bg-dark-700"
                  :disabled="pIdx === 0"
                  title="上移"
                  @click="moveProvider(pIdx, -1)"
                >
                  ↑
                </button>
                <button
                  type="button"
                  class="rounded p-1 text-xs text-gray-500 hover:bg-gray-100 disabled:opacity-30 dark:hover:bg-dark-700"
                  :disabled="pIdx === config.providers.length - 1"
                  title="下移"
                  @click="moveProvider(pIdx, 1)"
                >
                  ↓
                </button>
                <button
                  type="button"
                  class="btn btn-secondary btn-sm"
                  :disabled="!config.enabled || !(provider.api_key_configured || provider.api_key)"
                  @click="openTestDialog(provider.type)"
                >
                  测试此厂商
                </button>
                <button
                  type="button"
                  class="rounded px-2 py-1 text-xs text-gray-500 hover:bg-gray-100 dark:hover:bg-dark-700"
                  @click="toggleExpand(pIdx)"
                >
                  {{ expanded[pIdx] ? '收起' : '配置' }}
                </button>
                <button
                  type="button"
                  class="rounded px-2 py-1 text-xs text-red-500 hover:bg-red-50 dark:hover:bg-red-900/20"
                  @click="removeProvider(pIdx)"
                >
                  删除
                </button>
              </div>
            </div>

            <!-- Expanded Fields -->
            <div
              v-if="expanded[pIdx]"
              class="space-y-4 border-t border-gray-100 px-4 pb-4 pt-3 dark:border-dark-700"
            >
              <div>
                <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-300">
                  API Key
                </label>
                <div class="relative">
                  <input
                    v-model="provider.api_key"
                    :type="apiKeyVisible[pIdx] ? 'text' : 'password'"
                    class="input w-full pr-20 text-sm"
                    :placeholder="provider.api_key_configured ? '已保存（留空保持不变）' : '请输入 API Key'"
                  />
                  <div class="absolute inset-y-0 right-0 flex items-center gap-1 pr-2">
                    <button
                      type="button"
                      class="rounded px-1.5 py-0.5 text-xs text-gray-500 hover:text-gray-700 dark:hover:text-gray-200"
                      @click="apiKeyVisible[pIdx] = !apiKeyVisible[pIdx]"
                    >
                      {{ apiKeyVisible[pIdx] ? '隐藏' : '显示' }}
                    </button>
                    <button
                      v-if="provider.api_key"
                      type="button"
                      class="rounded px-1.5 py-0.5 text-xs text-gray-500 hover:text-gray-700 dark:hover:text-gray-200"
                      @click="copyApiKey(pIdx)"
                    >
                      复制
                    </button>
                  </div>
                </div>
              </div>

              <div class="grid gap-3 md:grid-cols-2">
                <div>
                  <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-300">
                    月配额上限（留空 = ∞ 无限制）
                  </label>
                  <input
                    v-model="provider.quota_limit"
                    type="number"
                    min="1"
                    class="input w-full text-sm"
                    placeholder="∞"
                  />
                </div>
                <div>
                  <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-300">
                    订阅起始日
                  </label>
                  <input
                    :value="formatSubscribedAt(provider.subscribed_at)"
                    type="date"
                    class="input w-full text-sm"
                    @input="
                      provider.subscribed_at = parseSubscribedAt(
                        ($event.target as HTMLInputElement).value,
                      )
                    "
                  />
                </div>
              </div>

              <div class="flex items-center gap-3">
                <span class="text-xs text-gray-500">已用配额</span>
                <div
                  v-if="provider.quota_limit != null && provider.quota_limit > 0"
                  class="h-1.5 flex-1 overflow-hidden rounded-full bg-gray-200 dark:bg-dark-600"
                >
                  <div
                    class="h-full rounded-full transition-all"
                    :class="
                      quotaPercentage(provider) > 90
                        ? 'bg-red-500'
                        : quotaPercentage(provider) > 70
                          ? 'bg-amber-500'
                          : 'bg-emerald-500'
                    "
                    :style="{ width: `${Math.min(quotaPercentage(provider), 100)}%` }"
                  />
                </div>
                <div v-else class="flex-1" />
                <span class="font-mono text-xs text-gray-500">
                  {{ provider.quota_used ?? 0 }} /
                  {{ provider.quota_limit != null && provider.quota_limit > 0 ? provider.quota_limit : '∞' }}
                </span>
                <button
                  v-if="(provider.quota_used ?? 0) > 0"
                  type="button"
                  class="text-xs text-primary-600 hover:text-primary-700"
                  @click="resetUsage(pIdx)"
                >
                  重置用量
                </button>
              </div>

              <div>
                <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-300">
                  代理（可选）
                </label>
                <ProxySelector v-model="provider.proxy_id" :proxies="proxies" />
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- Online Test Modal -->
    <div
      v-if="testDialogOpen"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4"
      @click.self="testDialogOpen = false"
    >
      <div class="w-full max-w-xl rounded-xl bg-white p-6 shadow-xl dark:bg-dark-800">
        <div class="mb-4 flex items-center justify-between">
          <h3 class="text-base font-semibold text-gray-900 dark:text-white">
            {{ testProvider ? `测试厂商：${providerLabel(testProvider)}` : '测试默认搜索路由' }}
          </h3>
          <button
            type="button"
            class="text-sm text-gray-400 hover:text-gray-600 dark:hover:text-gray-200"
            @click="testDialogOpen = false"
          >
            关闭
          </button>
        </div>

        <div class="flex gap-2">
          <input
            v-model="testQuery"
            type="text"
            class="input flex-1 text-sm"
            placeholder="输入测试关键词"
            @keydown.enter="runTest"
          />
          <button
            type="button"
            class="btn btn-primary btn-sm whitespace-nowrap"
            :disabled="testLoading"
            @click="runTest"
          >
            {{ testLoading ? '检索中…' : '执行测试' }}
          </button>
        </div>

        <div v-if="testResult" class="mt-4 space-y-3">
          <div
            class="flex items-center justify-between rounded-lg bg-emerald-50 px-3 py-2 text-xs text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300"
          >
            <span>
              本次实际命中厂商：<strong>{{ providerLabel(testResult.provider) }}</strong>
              <code class="ml-1 font-mono opacity-80">({{ testResult.provider }})</code>
            </span>
            <span>{{ testResult.results?.length ?? 0 }} 条结果</span>
          </div>

          <div class="max-h-72 space-y-2 overflow-y-auto pr-1">
            <a
              v-for="(item, idx) in testResult.results"
              :key="idx"
              :href="item.url"
              target="_blank"
              rel="noopener noreferrer"
              class="block rounded-lg border border-gray-200 p-3 hover:border-primary-400 dark:border-dark-600"
            >
              <div class="text-sm font-medium text-primary-600 dark:text-primary-400">
                {{ item.title }}
              </div>
              <div class="mt-0.5 truncate text-[11px] text-gray-400">
                {{ item.url }}
              </div>
              <p v-if="item.snippet" class="mt-1 line-clamp-2 text-xs text-gray-600 dark:text-gray-300">
                {{ item.snippet }}
              </p>
            </a>
          </div>
        </div>
      </div>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from "vue";
import { adminAPI } from "@/api";
import type {
  WebSearchEmulationConfig,
  WebSearchProviderConfig,
  WebSearchTestResult,
} from "@/api/admin/settings";
import AppLayout from "@/components/layout/AppLayout.vue";
import ProxySelector from "@/components/common/ProxySelector.vue";
import Select from "@/components/common/Select.vue";
import Toggle from "@/components/common/Toggle.vue";
import { useAppStore } from "@/stores/app";
import type { Proxy } from "@/types";
import { extractApiErrorMessage } from "@/utils/apiError";

const PROVIDER_OPTIONS: Array<{ value: WebSearchProviderConfig["type"]; label: string }> = [
  { value: "bocha", label: "Bocha (博查 AI)" },
  { value: "tavily", label: "Tavily" },
  { value: "exa", label: "Exa" },
  { value: "brave", label: "Brave Search" },
  { value: "searchapi", label: "SearchApi" },
];

const PROVIDER_LABEL_MAP = Object.fromEntries(
  PROVIDER_OPTIONS.map((o) => [o.value, o.label]),
) as Record<string, string>;

const DEFAULT_QUOTA_LIMIT = 1000;

const appStore = useAppStore();
const loading = ref(true);
const saving = ref(false);
const proxies = ref<Proxy[]>([]);

const config = reactive<WebSearchEmulationConfig>({
  enabled: false,
  default_provider: "",
  active_default_provider: "",
  providers: [],
});

const expanded = reactive<Record<number, boolean>>({});
const apiKeyVisible = reactive<Record<number, boolean>>({});

const testDialogOpen = ref(false);
const testProvider = ref("");
const testQuery = ref("2026 AI Agent 最新进展");
const testLoading = ref(false);
const testResult = ref<WebSearchTestResult | null>(null);

function providerLabel(type: string): string {
  return PROVIDER_LABEL_MAP[type] || type;
}

const activeDefaultProvider = computed(() => {
  if (config.providers.length === 0) return "";
  const chosen = (config.default_provider || "").trim();
  if (
    chosen &&
    config.providers.some(
      (p) => p.type === chosen && (p.api_key_configured || Boolean(p.api_key)),
    )
  ) {
    return chosen;
  }
  const firstWithKey = config.providers.find(
    (p) => p.api_key_configured || Boolean(p.api_key),
  );
  return firstWithKey?.type || chosen || config.providers[0].type;
});

const orderedChain = computed(() => {
  const def = activeDefaultProvider.value;
  if (!def) return config.providers;
  const primary = config.providers.filter((p) => p.type === def);
  const rest = config.providers.filter((p) => p.type !== def);
  return [...primary, ...rest];
});

function isDefault(type: string): boolean {
  return activeDefaultProvider.value === type;
}

function setDefaultProvider(type: string) {
  config.default_provider = type;
}

function onProviderTypeChange(idx: number) {
  const p = config.providers[idx];
  if (p && !config.default_provider) {
    config.default_provider = p.type;
  }
}

function toggleExpand(idx: number) {
  expanded[idx] = !expanded[idx];
}

function moveProvider(idx: number, delta: number) {
  const target = idx + delta;
  if (target < 0 || target >= config.providers.length) return;
  const copy = [...config.providers];
  const [item] = copy.splice(idx, 1);
  copy.splice(target, 0, item);
  config.providers = copy;
  const prevExpA = expanded[idx] ?? false;
  const prevExpB = expanded[target] ?? false;
  expanded[idx] = prevExpB;
  expanded[target] = prevExpA;
}

function addProvider() {
  const used = new Set(config.providers.map((p) => p.type));
  const nextType: WebSearchProviderConfig["type"] =
    PROVIDER_OPTIONS.find((o) => !used.has(o.value))?.value ?? "bocha";
  const idx = config.providers.length;
  config.providers.push({
    type: nextType,
    api_key: "",
    api_key_configured: false,
    quota_limit: DEFAULT_QUOTA_LIMIT,
    subscribed_at: null,
    proxy_id: null,
    expires_at: null,
  });
  if (!config.default_provider) {
    config.default_provider = nextType;
  }
  expanded[idx] = true;
}

function removeProvider(idx: number) {
  const removed = config.providers[idx];
  config.providers.splice(idx, 1);
  const newExpanded: Record<number, boolean> = {};
  const newVisible: Record<number, boolean> = {};
  for (let i = 0; i < config.providers.length; i++) {
    const oldIdx = i >= idx ? i + 1 : i;
    newExpanded[i] = expanded[oldIdx] ?? false;
    newVisible[i] = apiKeyVisible[oldIdx] ?? false;
  }
  Object.keys(expanded).forEach((k) => delete expanded[Number(k)]);
  Object.keys(apiKeyVisible).forEach((k) => delete apiKeyVisible[Number(k)]);
  Object.assign(expanded, newExpanded);
  Object.assign(apiKeyVisible, newVisible);
  if (removed && config.default_provider === removed.type) {
    config.default_provider = config.providers[0]?.type ?? "";
  }
}

function formatSubscribedAt(ts: number | null): string {
  if (!ts) return "";
  const d = new Date(ts * 1000);
  const y = d.getUTCFullYear();
  const m = String(d.getUTCMonth() + 1).padStart(2, "0");
  const day = String(d.getUTCDate()).padStart(2, "0");
  return `${y}-${m}-${day}`;
}

function parseSubscribedAt(dateStr: string): number | null {
  if (!dateStr) return null;
  return Math.floor(new Date(`${dateStr}T00:00:00Z`).getTime() / 1000);
}

function quotaPercentage(provider: WebSearchProviderConfig): number {
  if (!provider.quota_limit || provider.quota_limit <= 0) return 0;
  return ((provider.quota_used ?? 0) / provider.quota_limit) * 100;
}

async function copyApiKey(idx: number) {
  const key = config.providers[idx]?.api_key;
  if (!key) return;
  try {
    await navigator.clipboard.writeText(key);
    appStore.showSuccess("已复制 API Key");
  } catch {
    appStore.showError("复制失败");
  }
}

async function resetUsage(idx: number) {
  const provider = config.providers[idx];
  if (!provider) return;
  try {
    await adminAPI.settings.resetWebSearchUsage({
      provider_type: provider.type,
    });
    provider.quota_used = 0;
    appStore.showSuccess("已重置配额用量");
  } catch (err: unknown) {
    appStore.showError(extractApiErrorMessage(err, "重置失败"));
  }
}

function openTestDialog(providerType: string) {
  testProvider.value = providerType;
  testResult.value = null;
  testDialogOpen.value = true;
}

async function runTest() {
  testLoading.value = true;
  testResult.value = null;
  try {
    testResult.value = await adminAPI.settings.testWebSearchEmulation(
      testQuery.value.trim() || "2026 AI Agent 最新进展",
      testProvider.value || undefined,
    );
  } catch (err: unknown) {
    appStore.showError(extractApiErrorMessage(err, "测试失败"));
  } finally {
    testLoading.value = false;
  }
}

async function loadConfig() {
  loading.value = true;
  try {
    const [resp, proxiesResp] = await Promise.all([
      adminAPI.settings.getWebSearchEmulationConfig(),
      adminAPI.proxies.list().catch(() => ({ items: [] as Proxy[] })),
    ]);
    if (resp) {
      config.enabled = resp.enabled || false;
      config.default_provider = resp.default_provider || resp.active_default_provider || "";
      config.active_default_provider = resp.active_default_provider || "";
      config.providers = resp.providers || [];
    }
    proxies.value = proxiesResp.items || [];
  } catch (err: unknown) {
    appStore.showError(extractApiErrorMessage(err, "加载配置失败"));
  } finally {
    loading.value = false;
  }
}

async function saveConfig() {
  saving.value = true;
  try {
    const providers = config.providers.map((p) => ({
      ...p,
      quota_limit: Number(p.quota_limit) > 0 ? Number(p.quota_limit) : null,
    }));
    const saved = await adminAPI.settings.updateWebSearchEmulationConfig({
      enabled: config.enabled,
      default_provider: config.default_provider || providers[0]?.type || "",
      providers,
    });
    if (saved) {
      config.enabled = saved.enabled || false;
      config.default_provider = saved.default_provider || saved.active_default_provider || "";
      config.active_default_provider = saved.active_default_provider || "";
      config.providers = saved.providers || [];
    }
    appStore.showSuccess("联网搜索路由配置已保存");
  } catch (err: unknown) {
    appStore.showError(extractApiErrorMessage(err, "保存失败"));
  } finally {
    saving.value = false;
  }
}

onMounted(() => {
  void loadConfig();
});
</script>
