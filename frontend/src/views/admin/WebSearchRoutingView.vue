<template>
  <AppLayout>
    <TablePageLayout>
      <template #filters>
        <div class="flex flex-col justify-between gap-4 lg:flex-row lg:items-center">
          <!-- Left: Search + Status Filter + Global Switch -->
          <div class="flex flex-1 flex-wrap items-center gap-3">
            <div class="relative w-full sm:w-64">
              <Icon
                name="search"
                size="md"
                class="absolute left-3 top-1/2 -translate-y-1/2 text-gray-400 dark:text-gray-500"
              />
              <input
                v-model="searchQuery"
                type="text"
                placeholder="搜索渠道名称、厂商或地址..."
                class="input pl-10"
              />
            </div>

            <div class="w-36">
              <Select
                v-model="statusFilter"
                :options="statusFilterOptions"
                placeholder="全部状态"
              />
            </div>

            <div
              class="flex items-center gap-3 rounded-xl border border-gray-200 bg-white px-3.5 py-2 dark:border-dark-700 dark:bg-dark-800"
            >
              <span class="whitespace-nowrap text-xs font-medium text-gray-600 dark:text-gray-300">
                联网搜索总开关
              </span>
              <Toggle
                :modelValue="config.enabled"
                @update:modelValue="toggleGlobalEnabled"
              />
              <span
                class="whitespace-nowrap rounded-full px-2 py-0.5 text-[11px] font-medium"
                :class="
                  config.enabled && activeDefaultProvider
                    ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300'
                    : 'bg-gray-100 text-gray-500 dark:bg-dark-700 dark:text-gray-400'
                "
              >
                {{
                  activeDefaultProvider
                    ? `默认: ${providerLabel(activeDefaultProvider)}`
                    : "未就绪"
                }}
              </span>
            </div>
          </div>

          <!-- Right: Actions -->
          <div class="flex w-full flex-shrink-0 flex-wrap items-center justify-end gap-2 lg:w-auto">
            <button
              type="button"
              class="btn btn-secondary"
              :disabled="loading"
              title="刷新"
              @click="loadConfig"
            >
              <Icon name="refresh" size="md" :class="loading ? 'animate-spin' : ''" />
            </button>
            <button
              type="button"
              class="btn btn-secondary"
              :disabled="loading || !config.enabled || config.providers.length === 0"
              @click="openTestDialog('')"
            >
              <Icon name="play" size="sm" class="mr-1.5" />
              测试路由
            </button>
            <button
              type="button"
              class="btn btn-primary"
              :disabled="loading"
              @click="openCreateDialog"
            >
              <Icon name="plus" size="md" class="mr-1.5" />
              添加渠道
            </button>
          </div>
        </div>
      </template>

      <template #table>
        <DataTable
          :columns="columns"
          :data="filteredRows"
          :loading="loading"
          :clickable-rows="true"
          row-key="type"
          @rowClick="openDetailDialog"
        >
          <template #cell-priority="{ row }">
            <div class="flex items-center gap-2" @click.stop>
              <span class="w-6 font-mono text-xs text-gray-500 dark:text-gray-400">
                #{{ rowIndex(row.type) + 1 }}
              </span>
              <div class="flex items-center gap-0.5">
                <button
                  type="button"
                  class="rounded p-0.5 text-gray-400 hover:bg-gray-100 hover:text-gray-700 disabled:opacity-30 dark:hover:bg-dark-700 dark:hover:text-gray-200"
                  :disabled="rowIndex(row.type) <= 0 || saving"
                  title="上移"
                  @click="moveRow(row.type, -1)"
                >
                  <Icon name="chevronUp" size="xs" />
                </button>
                <button
                  type="button"
                  class="rounded p-0.5 text-gray-400 hover:bg-gray-100 hover:text-gray-700 disabled:opacity-30 dark:hover:bg-dark-700 dark:hover:text-gray-200"
                  :disabled="rowIndex(row.type) >= config.providers.length - 1 || saving"
                  title="下移"
                  @click="moveRow(row.type, 1)"
                >
                  <Icon name="chevronDown" size="xs" />
                </button>
              </div>
              <span
                v-if="isDefault(row.type)"
                class="inline-flex items-center rounded-full bg-primary-50 px-2 py-0.5 text-[11px] font-medium text-primary-700 dark:bg-primary-900/40 dark:text-primary-300"
              >
                默认首选
              </span>
            </div>
          </template>

          <template #cell-name="{ row }">
            <div class="flex flex-col">
              <span class="font-medium text-gray-900 dark:text-white">
                {{ row.name || providerLabel(row.type) }}
              </span>
              <span class="font-mono text-xs text-gray-400 dark:text-gray-500">
                {{ row.type }}
              </span>
            </div>
          </template>

          <template #cell-endpoint="{ row }">
            <code
              class="inline-block max-w-[260px] truncate rounded bg-gray-100 px-1.5 py-0.5 font-mono text-xs text-gray-700 dark:bg-dark-700 dark:text-gray-300"
              :title="resolvedEndpoint(row)"
            >
              {{ resolvedEndpoint(row) }}
            </code>
          </template>

          <template #cell-auth="{ row }">
            <div class="flex flex-col items-start gap-1">
              <span
                class="inline-flex items-center rounded-full px-2 py-0.5 text-[11px] font-medium"
                :class="
                  isRowReady(row)
                    ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300'
                    : 'bg-amber-50 text-amber-700 dark:bg-amber-900/30 dark:text-amber-300'
                "
              >
                {{
                  !providerMeta(row.type).requiresKey
                    ? "免 Key · 免费"
                    : row.api_key_configured || row.api_key
                      ? "Key 已配置"
                      : "未配 Key"
                }}
              </span>
              <span class="text-xs text-gray-500 dark:text-gray-400">
                {{ proxyName(row.proxy_id) }}
              </span>
            </div>
          </template>

          <template #cell-quota="{ row }">
            <div class="flex w-36 flex-col gap-1">
              <div class="flex items-center justify-between font-mono text-xs text-gray-600 dark:text-gray-300">
                <span>{{ row.quota_used ?? 0 }}</span>
                <span class="text-gray-400">
                  / {{ row.quota_limit != null && row.quota_limit > 0 ? row.quota_limit : "∞" }}
                </span>
              </div>
              <div
                v-if="row.quota_limit != null && row.quota_limit > 0"
                class="h-1.5 w-full overflow-hidden rounded-full bg-gray-200 dark:bg-dark-600"
              >
                <div
                  class="h-full rounded-full transition-all"
                  :class="
                    quotaPercentage(row) > 90
                      ? 'bg-red-500'
                      : quotaPercentage(row) > 70
                        ? 'bg-amber-500'
                        : 'bg-emerald-500'
                  "
                  :style="{ width: `${Math.min(quotaPercentage(row), 100)}%` }"
                />
              </div>
            </div>
          </template>

          <template #cell-enabled="{ row }">
            <div @click.stop>
              <Toggle
                :modelValue="row.enabled !== false"
                @update:modelValue="(val: boolean) => toggleProviderEnabled(row, val)"
              />
            </div>
          </template>

          <template #cell-actions="{ row }">
            <div class="flex items-center gap-1" @click.stop>
              <button
                type="button"
                class="flex flex-col items-center gap-0.5 rounded-lg p-1.5 text-gray-500 transition-colors hover:bg-gray-100 hover:text-primary-600 dark:hover:bg-dark-700 dark:hover:text-primary-400"
                @click="openDetailDialog(row)"
              >
                <Icon name="eye" size="sm" />
                <span class="text-xs">详情</span>
              </button>
              <button
                v-if="!isDefault(row.type)"
                type="button"
                class="flex flex-col items-center gap-0.5 rounded-lg p-1.5 text-gray-500 transition-colors hover:bg-primary-50 hover:text-primary-600 dark:hover:bg-primary-900/20 dark:hover:text-primary-400"
                :disabled="saving"
                @click="setDefaultProvider(row.type)"
              >
                <Icon name="checkCircle" size="sm" />
                <span class="text-xs">设为默认</span>
              </button>
              <button
                type="button"
                class="flex flex-col items-center gap-0.5 rounded-lg p-1.5 text-gray-500 transition-colors hover:bg-gray-100 hover:text-emerald-600 disabled:opacity-30 dark:hover:bg-dark-700 dark:hover:text-emerald-400"
                :disabled="!config.enabled || row.enabled === false || !isRowReady(row)"
                @click="openTestDialog(row.type)"
              >
                <Icon name="play" size="sm" />
                <span class="text-xs">测试</span>
              </button>
              <button
                type="button"
                class="flex flex-col items-center gap-0.5 rounded-lg p-1.5 text-gray-500 transition-colors hover:bg-gray-100 hover:text-primary-600 dark:hover:bg-dark-700 dark:hover:text-primary-400"
                @click="openEditDialog(row)"
              >
                <Icon name="edit" size="sm" />
                <span class="text-xs">编辑</span>
              </button>
              <button
                type="button"
                class="flex flex-col items-center gap-0.5 rounded-lg p-1.5 text-gray-500 transition-colors hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-900/20 dark:hover:text-red-400"
                @click="confirmDelete(row)"
              >
                <Icon name="trash" size="sm" />
                <span class="text-xs">删除</span>
              </button>
            </div>
          </template>

          <template #empty>
            <EmptyState
              title="暂无联网搜索渠道"
              action-text="添加渠道"
              @action="openCreateDialog"
            />
          </template>
        </DataTable>
      </template>

      <template #pagination>
        <div
          class="flex flex-wrap items-center justify-between gap-2 text-xs text-gray-500 dark:text-gray-400"
        >
          <span>
            共 {{ config.providers.length }} 个渠道 · 统一网关入口：
            <code class="rounded bg-gray-100 px-1.5 py-0.5 font-mono text-gray-700 dark:bg-dark-700 dark:text-gray-200">
              POST /v1/web_search
            </code>
          </span>
          <span v-if="orderedChainText">故障转移链：{{ orderedChainText }}</span>
        </div>
      </template>
    </TablePageLayout>

    <!-- Detail Dialog -->
    <BaseDialog
      :show="showDetailDialog"
      :title="detailRow ? `${detailRow.name || providerLabel(detailRow.type)} · 渠道详情` : '渠道详情'"
      width="wide"
      :close-on-click-outside="true"
      @close="showDetailDialog = false"
    >
      <div v-if="detailRow" class="space-y-6">
        <div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          <div class="rounded-xl border border-gray-200 bg-gray-50/70 p-3.5 dark:border-dark-700 dark:bg-dark-800/60">
            <div class="text-xs text-gray-500 dark:text-gray-400">渠道名称</div>
            <div class="mt-1 text-sm font-semibold text-gray-900 dark:text-white">
              {{ detailRow.name || providerLabel(detailRow.type) }}
            </div>
          </div>
          <div class="rounded-xl border border-gray-200 bg-gray-50/70 p-3.5 dark:border-dark-700 dark:bg-dark-800/60">
            <div class="text-xs text-gray-500 dark:text-gray-400">厂商标识</div>
            <div class="mt-1 font-mono text-sm font-medium text-gray-900 dark:text-white">
              {{ detailRow.type }}
            </div>
          </div>
          <div class="rounded-xl border border-gray-200 bg-gray-50/70 p-3.5 dark:border-dark-700 dark:bg-dark-800/60">
            <div class="text-xs text-gray-500 dark:text-gray-400">顺位 / 状态</div>
            <div class="mt-1 flex flex-wrap items-center gap-1.5 text-xs">
              <span class="font-mono text-gray-700 dark:text-gray-200">
                #{{ rowIndex(detailRow.type) + 1 }}
              </span>
              <span
                v-if="isDefault(detailRow.type)"
                class="rounded-full bg-primary-100 px-2 py-0.5 font-medium text-primary-700 dark:bg-primary-900/40 dark:text-primary-300"
              >
                默认首选
              </span>
              <span
                class="rounded-full px-2 py-0.5 font-medium"
                :class="
                  detailRow.enabled !== false
                    ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300'
                    : 'bg-gray-200 text-gray-600 dark:bg-dark-700 dark:text-gray-300'
                "
              >
                {{ detailRow.enabled !== false ? "已启用" : "已停用" }}
              </span>
            </div>
          </div>
          <div class="rounded-xl border border-gray-200 bg-gray-50/70 p-3.5 dark:border-dark-700 dark:bg-dark-800/60 sm:col-span-2">
            <div class="text-xs text-gray-500 dark:text-gray-400">上游搜索端点</div>
            <div class="mt-1 truncate font-mono text-xs text-gray-800 dark:text-gray-200" :title="resolvedEndpoint(detailRow)">
              {{ resolvedEndpoint(detailRow) }}
            </div>
          </div>
          <div class="rounded-xl border border-gray-200 bg-gray-50/70 p-3.5 dark:border-dark-700 dark:bg-dark-800/60">
            <div class="text-xs text-gray-500 dark:text-gray-400">密钥 / 代理</div>
            <div class="mt-1 flex items-center gap-2 text-xs">
              <span
                class="rounded-full px-2 py-0.5 font-medium"
                :class="
                  isRowReady(detailRow)
                    ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300'
                    : 'bg-amber-50 text-amber-700 dark:bg-amber-900/30 dark:text-amber-300'
                "
              >
                {{
                  !providerMeta(detailRow.type).requiresKey
                    ? "免 Key · 免费"
                    : detailRow.api_key_configured || detailRow.api_key
                      ? "Key 已配置"
                      : "未配 Key"
                }}
              </span>
              <span class="text-gray-600 dark:text-gray-300">{{ proxyName(detailRow.proxy_id) }}</span>
            </div>
          </div>
          <div class="rounded-xl border border-gray-200 bg-gray-50/70 p-3.5 dark:border-dark-700 dark:bg-dark-800/60">
            <div class="text-xs text-gray-500 dark:text-gray-400">当月配额用量</div>
            <div class="mt-1 flex items-center justify-between gap-2">
              <span class="font-mono text-sm text-gray-900 dark:text-white">
                {{ detailRow.quota_used ?? 0 }} /
                {{ detailRow.quota_limit != null && detailRow.quota_limit > 0 ? detailRow.quota_limit : "∞" }}
              </span>
              <button
                v-if="(detailRow.quota_used ?? 0) > 0"
                type="button"
                class="text-xs text-primary-600 hover:underline dark:text-primary-400"
                @click="handleResetUsage(detailRow.type)"
              >
                重置用量
              </button>
            </div>
          </div>
          <div class="rounded-xl border border-gray-200 bg-gray-50/70 p-3.5 dark:border-dark-700 dark:bg-dark-800/60">
            <div class="text-xs text-gray-500 dark:text-gray-400">订阅起始日</div>
            <div class="mt-1 font-mono text-sm text-gray-900 dark:text-white">
              {{ formatDateDisplay(detailRow.subscribed_at) || "-" }}
            </div>
          </div>
          <div class="rounded-xl border border-gray-200 bg-gray-50/70 p-3.5 dark:border-dark-700 dark:bg-dark-800/60">
            <div class="text-xs text-gray-500 dark:text-gray-400">过期时间</div>
            <div class="mt-1 font-mono text-sm text-gray-900 dark:text-white">
              {{ formatDateDisplay(detailRow.expires_at) || "-" }}
            </div>
          </div>
        </div>

        <!-- Inline live search verification -->
        <div class="rounded-xl border border-gray-200 p-4 dark:border-dark-700">
          <div class="mb-3 flex items-center justify-between">
            <span class="text-sm font-medium text-gray-900 dark:text-white">
              在线检索测试
            </span>
            <code class="rounded bg-gray-100 px-1.5 py-0.5 font-mono text-[11px] text-gray-600 dark:bg-dark-700 dark:text-gray-300">
              POST /v1/web_search
            </code>
          </div>
          <div class="flex gap-2">
            <input
              v-model="detailTestQuery"
              type="text"
              class="input flex-1 text-sm"
              placeholder="输入测试关键词"
              @keydown.enter="runDetailTest"
            />
            <button
              type="button"
              class="btn btn-primary btn-sm whitespace-nowrap"
              :disabled="
                detailTestLoading ||
                !config.enabled ||
                detailRow.enabled === false ||
                !isRowReady(detailRow)
              "
              @click="runDetailTest"
            >
              {{ detailTestLoading ? "检索中…" : "执行测试" }}
            </button>
          </div>
          <div v-if="detailTestResult" class="mt-3 space-y-2">
            <div class="flex items-center justify-between rounded-lg bg-emerald-50 px-3 py-2 text-xs text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300">
              <span>
                命中厂商：<strong>{{ providerLabel(detailTestResult.provider) }}</strong>
                <code class="ml-1 font-mono opacity-80">({{ detailTestResult.provider }})</code>
              </span>
              <span>{{ detailTestResult.results?.length ?? 0 }} 条结果</span>
            </div>
            <div class="max-h-56 space-y-2 overflow-y-auto pr-1">
              <a
                v-for="(item, idx) in detailTestResult.results"
                :key="idx"
                :href="item.url"
                target="_blank"
                rel="noopener noreferrer"
                class="block rounded-lg border border-gray-200 p-2.5 hover:border-primary-400 dark:border-dark-600"
              >
                <div class="text-sm font-medium text-primary-600 dark:text-primary-400">
                  {{ item.title }}
                </div>
                <div class="mt-0.5 truncate text-[11px] text-gray-400">{{ item.url }}</div>
                <p v-if="item.snippet" class="mt-1 line-clamp-2 text-xs text-gray-600 dark:text-gray-300">
                  {{ item.snippet }}
                </p>
              </a>
            </div>
          </div>
        </div>
      </div>

      <template #footer>
        <div class="flex w-full items-center justify-between gap-3">
          <div>
            <button
              v-if="detailRow && !isDefault(detailRow.type)"
              type="button"
              class="btn btn-secondary"
              :disabled="saving"
              @click="setDefaultProvider(detailRow.type)"
            >
              设为默认首选
            </button>
          </div>
          <div class="flex items-center gap-2">
            <button type="button" class="btn btn-secondary" @click="showDetailDialog = false">
              关闭
            </button>
            <button
              v-if="detailRow"
              type="button"
              class="btn btn-primary"
              @click="switchDetailToEdit"
            >
              编辑渠道
            </button>
          </div>
        </div>
      </template>
    </BaseDialog>

    <!-- Create / Edit Form Dialog -->
    <BaseDialog
      :show="showFormDialog"
      :title="editingType ? `编辑搜索渠道 · ${providerLabel(editingType)}` : '添加联网搜索渠道'"
      width="normal"
      @close="closeFormDialog"
    >
      <form class="space-y-4" @submit.prevent="submitForm">
        <div>
          <label class="mb-1 block text-sm font-medium text-gray-700 dark:text-gray-300">
            厂商
          </label>
          <Select
            v-model="form.type"
            :options="editingType ? PROVIDER_OPTIONS : availableProviderOptions"
            :disabled="Boolean(editingType)"
            @update:model-value="onFormTypeChange"
          />
        </div>

        <div>
          <label class="mb-1 block text-sm font-medium text-gray-700 dark:text-gray-300">
            渠道名称
          </label>
          <input
            v-model="form.name"
            type="text"
            class="input w-full"
            :placeholder="providerLabel(form.type)"
          />
        </div>

        <div>
          <label class="mb-1 block text-sm font-medium text-gray-700 dark:text-gray-300">
            接口 Base URL（可选）
          </label>
          <input
            v-model="form.base_url"
            type="text"
            class="input w-full font-mono text-sm"
            :placeholder="providerMeta(form.type).defaultBaseUrl"
          />
        </div>

        <div>
          <label class="mb-1 block text-sm font-medium text-gray-700 dark:text-gray-300">
            API Key
          </label>
          <div class="relative">
            <input
              v-model="form.api_key"
              :type="formKeyVisible ? 'text' : 'password'"
              :disabled="!providerMeta(form.type).requiresKey"
              class="input w-full pr-14 font-mono text-sm disabled:opacity-60"
              :placeholder="
                !providerMeta(form.type).requiresKey
                  ? '免费公网搜索无需配置 API Key'
                  : form.api_key_configured
                    ? '已配置，留空保持不变'
                    : '请输入 API Key'
              "
            />
            <button
              v-if="providerMeta(form.type).requiresKey"
              type="button"
              class="absolute right-2.5 top-1/2 -translate-y-1/2 text-xs text-gray-400 hover:text-gray-600 dark:hover:text-gray-200"
              @click="formKeyVisible = !formKeyVisible"
            >
              {{ formKeyVisible ? "隐藏" : "显示" }}
            </button>
          </div>
        </div>

        <div class="grid gap-4 sm:grid-cols-2">
          <div>
            <label class="mb-1 block text-sm font-medium text-gray-700 dark:text-gray-300">
              月配额上限
            </label>
            <input
              v-model="form.quota_limit"
              type="number"
              min="1"
              class="input w-full"
              placeholder="留空不限"
            />
          </div>
          <div>
            <label class="mb-1 block text-sm font-medium text-gray-700 dark:text-gray-300">
              订阅起始日
            </label>
            <input v-model="form.subscribed_at" type="date" class="input w-full" />
          </div>
        </div>

        <div class="grid gap-4 sm:grid-cols-2">
          <div>
            <label class="mb-1 block text-sm font-medium text-gray-700 dark:text-gray-300">
              过期日期
            </label>
            <input v-model="form.expires_at" type="date" class="input w-full" />
          </div>
          <div>
            <label class="mb-1 block text-sm font-medium text-gray-700 dark:text-gray-300">
              代理（可选）
            </label>
            <ProxySelector v-model="form.proxy_id" :proxies="proxies" />
          </div>
        </div>

        <div class="flex flex-wrap items-center justify-between gap-4 border-t border-gray-100 pt-4 dark:border-dark-700">
          <label class="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
            <Toggle v-model="form.enabled" />
            <span>启用此渠道</span>
          </label>
          <label class="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
            <Toggle v-model="form.is_default" />
            <span>设为默认首选</span>
          </label>
        </div>
      </form>

      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="closeFormDialog">
            取消
          </button>
          <button
            type="button"
            class="btn btn-primary"
            :disabled="saving"
            @click="submitForm"
          >
            {{ saving ? "保存中…" : "保存" }}
          </button>
        </div>
      </template>
    </BaseDialog>

    <!-- Route / Provider Test Dialog -->
    <BaseDialog
      :show="testDialogOpen"
      :title="testProvider ? `测试渠道 · ${providerLabel(testProvider)}` : '测试默认搜索路由'"
      width="wide"
      :close-on-click-outside="true"
      @close="testDialogOpen = false"
    >
      <div class="space-y-4">
        <div class="flex gap-2">
          <input
            v-model="testQuery"
            type="text"
            class="input flex-1"
            placeholder="输入测试关键词"
            @keydown.enter="runTest"
          />
          <button
            type="button"
            class="btn btn-primary whitespace-nowrap"
            :disabled="testLoading"
            @click="runTest"
          >
            {{ testLoading ? "检索中…" : "执行测试" }}
          </button>
        </div>

        <div v-if="testResult" class="space-y-3">
          <div class="flex items-center justify-between rounded-lg bg-emerald-50 px-3 py-2 text-xs text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300">
            <span>
              实际命中厂商：<strong>{{ providerLabel(testResult.provider) }}</strong>
              <code class="ml-1 font-mono opacity-80">({{ testResult.provider }})</code>
            </span>
            <span>{{ testResult.results?.length ?? 0 }} 条结果</span>
          </div>

          <div class="max-h-80 space-y-2 overflow-y-auto pr-1">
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
              <div class="mt-0.5 truncate text-[11px] text-gray-400">{{ item.url }}</div>
              <p v-if="item.snippet" class="mt-1 line-clamp-2 text-xs text-gray-600 dark:text-gray-300">
                {{ item.snippet }}
              </p>
            </a>
          </div>
        </div>
      </div>

      <template #footer>
        <div class="flex justify-end">
          <button type="button" class="btn btn-secondary" @click="testDialogOpen = false">
            关闭
          </button>
        </div>
      </template>
    </BaseDialog>

    <!-- Delete Confirmation -->
    <ConfirmDialog
      :show="showDeleteDialog"
      title="删除联网搜索渠道"
      :message="
        deleteTarget
          ? `确认删除「${deleteTarget.name || providerLabel(deleteTarget.type)} (${deleteTarget.type})」？`
          : ''
      "
      confirm-text="删除"
      :danger="true"
      @confirm="executeDelete"
      @cancel="showDeleteDialog = false"
    />
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from "vue";
import { adminAPI } from "@/api";
import type {
  WebSearchEmulationConfig,
  WebSearchProviderConfig,
  WebSearchProviderType,
  WebSearchTestResult,
} from "@/api/admin/settings";
import AppLayout from "@/components/layout/AppLayout.vue";
import TablePageLayout from "@/components/layout/TablePageLayout.vue";
import DataTable from "@/components/common/DataTable.vue";
import BaseDialog from "@/components/common/BaseDialog.vue";
import ConfirmDialog from "@/components/common/ConfirmDialog.vue";
import EmptyState from "@/components/common/EmptyState.vue";
import ProxySelector from "@/components/common/ProxySelector.vue";
import Select from "@/components/common/Select.vue";
import Toggle from "@/components/common/Toggle.vue";
import Icon from "@/components/icons/Icon.vue";
import type { Column } from "@/components/common/types";
import { useAppStore } from "@/stores/app";
import type { Proxy } from "@/types";
import { extractApiErrorMessage } from "@/utils/apiError";

interface ProviderMeta {
  value: WebSearchProviderType;
  label: string;
  defaultBaseUrl: string;
  defaultPath: string;
  requiresKey: boolean;
}

const PROVIDER_META: ProviderMeta[] = [
  {
    value: "deepseek",
    label: "DeepSeek Search",
    defaultBaseUrl: "https://api.deepseek.com",
    defaultPath: "/v1/tools/search",
    requiresKey: true,
  },
  {
    value: "google",
    label: "Google Gemini Search",
    defaultBaseUrl: "https://generativelanguage.googleapis.com",
    defaultPath: "/v1beta/models/gemini-2.5-flash:generateContent",
    requiresKey: true,
  },
  {
    value: "serper",
    label: "Google Serper",
    defaultBaseUrl: "https://google.serper.dev",
    defaultPath: "/search",
    requiresKey: true,
  },
  {
    value: "bocha",
    label: "Bocha (博查 AI)",
    defaultBaseUrl: "https://api.bochaai.com",
    defaultPath: "/v1/web-search",
    requiresKey: true,
  },
  {
    value: "tavily",
    label: "Tavily",
    defaultBaseUrl: "https://api.tavily.com",
    defaultPath: "/search",
    requiresKey: true,
  },
  {
    value: "exa",
    label: "Exa",
    defaultBaseUrl: "https://api.exa.ai",
    defaultPath: "/search",
    requiresKey: true,
  },
  {
    value: "brave",
    label: "Brave Search",
    defaultBaseUrl: "https://api.search.brave.com",
    defaultPath: "/res/v1/web/search",
    requiresKey: true,
  },
  {
    value: "searchapi",
    label: "SearchApi (Google)",
    defaultBaseUrl: "https://www.searchapi.io",
    defaultPath: "/api/v1/search",
    requiresKey: true,
  },
  {
    value: "duckduckgo",
    label: "免费公网搜索 (Bing / DuckDuckGo)",
    defaultBaseUrl: "https://www.bing.com",
    defaultPath: "/search?format=rss",
    requiresKey: false,
  },
];

const PROVIDER_META_MAP = Object.fromEntries(
  PROVIDER_META.map((item) => [item.value, item]),
) as Record<WebSearchProviderType, ProviderMeta>;

const PROVIDER_OPTIONS = PROVIDER_META.map((item) => ({
  value: item.value,
  label: item.label,
}));

const statusFilterOptions = [
  { value: "", label: "全部状态" },
  { value: "enabled", label: "已启用" },
  { value: "disabled", label: "已停用" },
  { value: "missing_key", label: "未配 Key" },
];

const columns: Column[] = [
  { key: "priority", label: "顺位" },
  { key: "name", label: "渠道名称 / 厂商" },
  { key: "endpoint", label: "接口地址" },
  { key: "auth", label: "密钥 / 代理" },
  { key: "quota", label: "配额用量" },
  { key: "enabled", label: "启用" },
  { key: "actions", label: "操作" },
];

const appStore = useAppStore();
const loading = ref(true);
const saving = ref(false);
const proxies = ref<Proxy[]>([]);
const searchQuery = ref("");
const statusFilter = ref("");

const config = reactive<WebSearchEmulationConfig>({
  enabled: false,
  default_provider: "",
  active_default_provider: "",
  providers: [],
});

// Detail dialog
const showDetailDialog = ref(false);
const detailType = ref<WebSearchProviderType | null>(null);
const detailTestQuery = ref("2026 AI search API");
const detailTestLoading = ref(false);
const detailTestResult = ref<WebSearchTestResult | null>(null);

// Form dialog (Create / Edit)
const showFormDialog = ref(false);
const editingType = ref<WebSearchProviderType | null>(null);
const formKeyVisible = ref(false);
const form = reactive({
  type: "deepseek" as WebSearchProviderType,
  name: "",
  base_url: "",
  api_key: "",
  api_key_configured: false,
  quota_limit: "" as string | number,
  subscribed_at: "",
  expires_at: "",
  proxy_id: null as number | null,
  enabled: true,
  is_default: false,
});

// Global / row test dialog
const testDialogOpen = ref(false);
const testProvider = ref("");
const testQuery = ref("2026 AI search API");
const testLoading = ref(false);
const testResult = ref<WebSearchTestResult | null>(null);

// Delete confirmation
const showDeleteDialog = ref(false);
const deleteTarget = ref<WebSearchProviderConfig | null>(null);

function providerMeta(type: string): ProviderMeta {
  return (
    PROVIDER_META_MAP[type as WebSearchProviderType] || PROVIDER_META[0]
  );
}

function providerLabel(type: string): string {
  return PROVIDER_META_MAP[type as WebSearchProviderType]?.label || type;
}

function isRowReady(row: WebSearchProviderConfig): boolean {
  return Boolean(
    !providerMeta(row.type).requiresKey ||
      row.api_key_configured ||
      row.api_key,
  );
}

function resolvedEndpoint(row: WebSearchProviderConfig): string {
  const meta = providerMeta(row.type);
  const custom = (row.base_url || "").trim().replace(/\/+$/, "");
  if (!custom) {
    return `${meta.defaultBaseUrl}${meta.defaultPath}`;
  }
  const stripped = custom.replace(/\/v1$/, "");
  return meta.defaultPath.startsWith("/v1/")
    ? `${stripped}${meta.defaultPath}`
    : `${custom}${meta.defaultPath}`;
}

function proxyName(proxyId: number | null): string {
  if (!proxyId) return "直连";
  const found = proxies.value.find((p) => p.id === proxyId);
  return found ? found.name : `代理 #${proxyId}`;
}

function rowIndex(type: string): number {
  return config.providers.findIndex((p) => p.type === type);
}

function quotaPercentage(p: WebSearchProviderConfig): number {
  if (!p.quota_limit || p.quota_limit <= 0) return 0;
  return ((p.quota_used ?? 0) / p.quota_limit) * 100;
}

function formatDateInput(ts: number | null): string {
  if (!ts) return "";
  const d = new Date(ts * 1000);
  if (Number.isNaN(d.getTime())) return "";
  return d.toISOString().slice(0, 10);
}

function formatDateDisplay(ts: number | null): string {
  return formatDateInput(ts);
}

function parseDateInput(value: string): number | null {
  if (!value) return null;
  const d = new Date(`${value}T00:00:00Z`);
  if (Number.isNaN(d.getTime())) return null;
  return Math.floor(d.getTime() / 1000);
}

const activeDefaultProvider = computed(() => {
  const enabledList = config.providers.filter((p) => p.enabled !== false);
  const def = (config.default_provider || "").trim().toLowerCase();
  if (def) {
    const matchKeyed = enabledList.find(
      (p) =>
        p.type === def &&
        providerMeta(p.type).requiresKey &&
        (p.api_key_configured || p.api_key),
    );
    if (matchKeyed) return matchKeyed.type;
  }
  const firstKeyed = enabledList.find(
    (p) =>
      providerMeta(p.type).requiresKey &&
      (p.api_key_configured || p.api_key),
  );
  if (firstKeyed) return firstKeyed.type;
  const firstFree = enabledList.find((p) => !providerMeta(p.type).requiresKey);
  if (firstFree) return firstFree.type;
  return "";
});

function isDefault(type: string): boolean {
  const cur = (config.default_provider || activeDefaultProvider.value || "").toLowerCase();
  return cur !== "" && cur === type.toLowerCase();
}

const orderedChainText = computed(() => {
  const enabled = config.providers.filter((p) => p.enabled !== false);
  if (enabled.length === 0) return "";
  const def = (config.default_provider || activeDefaultProvider.value || "").toLowerCase();
  const primary = enabled.filter((p) => p.type === def);
  const rest = enabled.filter((p) => p.type !== def);
  return [...primary, ...rest].map((p) => p.name || providerLabel(p.type)).join(" → ");
});

const filteredRows = computed(() => {
  const q = searchQuery.value.trim().toLowerCase();
  return config.providers.filter((p) => {
    if (statusFilter.value === "enabled" && p.enabled === false) return false;
    if (statusFilter.value === "disabled" && p.enabled !== false) return false;
    if (statusFilter.value === "missing_key" && isRowReady(p)) return false;
    if (!q) return true;
    const hay = `${p.name || ""} ${providerLabel(p.type)} ${p.type} ${resolvedEndpoint(p)}`.toLowerCase();
    return hay.includes(q);
  });
});

const availableProviderOptions = computed(() => {
  const used = new Set(config.providers.map((p) => p.type));
  return PROVIDER_OPTIONS.filter((opt) => !used.has(opt.value));
});

const detailRow = computed(() => {
  if (!detailType.value) return null;
  return config.providers.find((p) => p.type === detailType.value) || null;
});

function applyResponse(data: WebSearchEmulationConfig) {
  config.enabled = Boolean(data.enabled);
  config.providers = (data.providers || []).map((p) => ({
    ...p,
    enabled: p.enabled !== false,
    api_key: "",
    proxy_id: p.proxy_id ?? null,
    quota_limit: p.quota_limit ?? null,
    subscribed_at: p.subscribed_at ?? null,
    expires_at: p.expires_at ?? null,
  }));
  config.active_default_provider = data.active_default_provider || "";
  config.default_provider =
    data.default_provider ||
    data.active_default_provider ||
    config.providers[0]?.type ||
    "";
}

function buildPayload(
  nextEnabled: boolean,
  nextDefault: string,
  nextProviders: WebSearchProviderConfig[],
): WebSearchEmulationConfig {
  const normalizedDefault =
    nextProviders.some((p) => p.type === nextDefault)
      ? nextDefault
      : nextProviders[0]?.type || "";
  return {
    enabled: nextEnabled,
    default_provider: normalizedDefault,
    providers: nextProviders.map((p) => ({
      type: p.type,
      name: (p.name || "").trim() || undefined,
      base_url: (p.base_url || "").trim() || undefined,
      enabled: p.enabled !== false,
      api_key: (p.api_key || "").trim(),
      api_key_configured: p.api_key_configured,
      quota_limit: p.quota_limit != null && p.quota_limit > 0 ? Number(p.quota_limit) : null,
      subscribed_at: p.subscribed_at ?? null,
      proxy_id: p.proxy_id ?? null,
      expires_at: p.expires_at ?? null,
    })),
  };
}

async function persist(payload: WebSearchEmulationConfig, successMsg: string) {
  saving.value = true;
  try {
    const updated = await adminAPI.settings.updateWebSearchEmulationConfig(payload);
    applyResponse(updated);
    appStore.showSuccess(successMsg);
  } catch (err) {
    appStore.showError(extractApiErrorMessage(err, "保存失败"));
    throw err;
  } finally {
    saving.value = false;
  }
}

async function loadConfig() {
  loading.value = true;
  try {
    const [cfg, proxyRes] = await Promise.all([
      adminAPI.settings.getWebSearchEmulationConfig(),
      adminAPI.proxies.list(1, 200).catch(() => ({ items: [] as Proxy[] })),
    ]);
    applyResponse(cfg);
    proxies.value = proxyRes.items || [];
  } catch (err) {
    appStore.showError(extractApiErrorMessage(err, "加载联网搜索配置失败"));
  } finally {
    loading.value = false;
  }
}

async function toggleGlobalEnabled(val: boolean) {
  const payload = buildPayload(val, config.default_provider || "", config.providers);
  await persist(payload, val ? "已启用联网搜索路由" : "已停用联网搜索路由");
}

async function toggleProviderEnabled(row: WebSearchProviderConfig, val: boolean) {
  const next = config.providers.map((p) =>
    p.type === row.type ? { ...p, enabled: val } : p,
  );
  const payload = buildPayload(config.enabled, config.default_provider || "", next);
  await persist(payload, val ? "已启用渠道" : "已停用渠道");
}

async function setDefaultProvider(type: string) {
  const payload = buildPayload(config.enabled, type, config.providers);
  await persist(payload, `已设为默认首选：${providerLabel(type)}`);
}

async function moveRow(type: string, delta: number) {
  const idx = rowIndex(type);
  const target = idx + delta;
  if (idx < 0 || target < 0 || target >= config.providers.length) return;
  const next = [...config.providers];
  const [item] = next.splice(idx, 1);
  next.splice(target, 0, item);
  const payload = buildPayload(config.enabled, config.default_provider || "", next);
  await persist(payload, "已调整顺位");
}

function openDetailDialog(row: WebSearchProviderConfig) {
  detailType.value = row.type;
  detailTestResult.value = null;
  showDetailDialog.value = true;
}

function switchDetailToEdit() {
  if (!detailRow.value) return;
  const row = detailRow.value;
  showDetailDialog.value = false;
  openEditDialog(row);
}

function openCreateDialog() {
  if (availableProviderOptions.value.length === 0) {
    appStore.showInfo("全部支持的搜索厂商均已添加，请直接编辑现有渠道");
    return;
  }
  editingType.value = null;
  formKeyVisible.value = false;
  const firstType = availableProviderOptions.value[0].value;
  form.type = firstType;
  form.name = providerLabel(firstType);
  form.base_url = providerMeta(firstType).defaultBaseUrl;
  form.api_key = "";
  form.api_key_configured = false;
  form.quota_limit = "";
  form.subscribed_at = "";
  form.expires_at = "";
  form.proxy_id = null;
  form.enabled = true;
  form.is_default = config.providers.length === 0 || firstType === "deepseek";
  showFormDialog.value = true;
}

function openEditDialog(row: WebSearchProviderConfig) {
  editingType.value = row.type;
  formKeyVisible.value = false;
  form.type = row.type;
  form.name = row.name || providerLabel(row.type);
  form.base_url = (row.base_url || "").trim() || providerMeta(row.type).defaultBaseUrl;
  form.api_key = "";
  form.api_key_configured = row.api_key_configured;
  form.quota_limit = row.quota_limit != null && row.quota_limit > 0 ? row.quota_limit : "";
  form.subscribed_at = formatDateInput(row.subscribed_at);
  form.expires_at = formatDateInput(row.expires_at);
  form.proxy_id = row.proxy_id ?? null;
  form.enabled = row.enabled !== false;
  form.is_default = isDefault(row.type);
  showFormDialog.value = true;
}

function onFormTypeChange() {
  if (!editingType.value) {
    form.name = providerLabel(form.type);
    form.base_url = providerMeta(form.type).defaultBaseUrl;
  }
}

function closeFormDialog() {
  showFormDialog.value = false;
  editingType.value = null;
}

async function submitForm() {
  const limitNum =
    form.quota_limit !== "" && Number(form.quota_limit) > 0
      ? Number(form.quota_limit)
      : null;
  const entry: WebSearchProviderConfig = {
    type: form.type,
    name: form.name.trim() || providerLabel(form.type),
    base_url: form.base_url.trim() || providerMeta(form.type).defaultBaseUrl,
    enabled: form.enabled,
    api_key: providerMeta(form.type).requiresKey ? form.api_key.trim() : "",
    api_key_configured: form.api_key_configured || Boolean(form.api_key.trim()),
    quota_limit: limitNum,
    subscribed_at: parseDateInput(form.subscribed_at),
    expires_at: parseDateInput(form.expires_at),
    proxy_id: form.proxy_id ?? null,
  };

  let nextProviders: WebSearchProviderConfig[];
  if (editingType.value) {
    nextProviders = config.providers.map((p) =>
      p.type === editingType.value ? entry : p,
    );
  } else {
    nextProviders = [...config.providers, entry];
  }

  let nextDefault = config.default_provider || "";
  if (form.is_default) {
    nextDefault = entry.type;
  } else if (editingType.value && nextDefault === editingType.value) {
    nextDefault = nextProviders.find((p) => p.enabled !== false)?.type || nextProviders[0]?.type || "";
  }

  const nextEnabled = editingType.value ? config.enabled : config.enabled || Boolean(entry.api_key);
  const payload = buildPayload(nextEnabled, nextDefault, nextProviders);
  await persist(payload, editingType.value ? "渠道已更新" : "渠道已添加");
  closeFormDialog();
}

function confirmDelete(row: WebSearchProviderConfig) {
  deleteTarget.value = row;
  showDeleteDialog.value = true;
}

async function executeDelete() {
  if (!deleteTarget.value) return;
  const targetType = deleteTarget.value.type;
  const nextProviders = config.providers.filter((p) => p.type !== targetType);
  const nextDefault =
    config.default_provider === targetType
      ? nextProviders[0]?.type || ""
      : config.default_provider || "";
  const payload = buildPayload(config.enabled, nextDefault, nextProviders);
  await persist(payload, "渠道已删除");
  showDeleteDialog.value = false;
  deleteTarget.value = null;
  if (detailType.value === targetType) {
    showDetailDialog.value = false;
    detailType.value = null;
  }
}

async function handleResetUsage(type: string) {
  try {
    await adminAPI.settings.resetWebSearchUsage({ provider_type: type });
    const target = config.providers.find((p) => p.type === type);
    if (target) target.quota_used = 0;
    appStore.showSuccess("已重置配额计数");
  } catch (err) {
    appStore.showError(extractApiErrorMessage(err, "重置用量失败"));
  }
}

function openTestDialog(providerType: string) {
  testProvider.value = providerType;
  testResult.value = null;
  testDialogOpen.value = true;
}

async function runTest() {
  const q = testQuery.value.trim();
  if (!q) return;
  testLoading.value = true;
  testResult.value = null;
  try {
    testResult.value = await adminAPI.settings.testWebSearchEmulation(
      q,
      testProvider.value || undefined,
    );
  } catch (err) {
    appStore.showError(extractApiErrorMessage(err, "检索测试失败"));
  } finally {
    testLoading.value = false;
  }
}

async function runDetailTest() {
  if (!detailRow.value) return;
  const q = detailTestQuery.value.trim();
  if (!q) return;
  detailTestLoading.value = true;
  detailTestResult.value = null;
  try {
    detailTestResult.value = await adminAPI.settings.testWebSearchEmulation(
      q,
      detailRow.value.type,
    );
  } catch (err) {
    appStore.showError(extractApiErrorMessage(err, "检索测试失败"));
  } finally {
    detailTestLoading.value = false;
  }
}

onMounted(loadConfig);
</script>
