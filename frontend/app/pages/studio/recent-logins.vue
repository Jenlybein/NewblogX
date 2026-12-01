<script setup lang="ts">
import { ref } from "vue";
import { NButton, NList, NListItem, NTag, NThing, useDialog, useMessage } from "naive-ui";
import LoadingSkeleton from "~/components/common/LoadingSkeleton.vue";
import StudioEmptyState from "~/components/studio/StudioEmptyState.vue";
import { getUserSessions, revokeUserSession } from "~/services/studio";
import { confirmDestructive } from "~/utils/confirmDestructive";
import { formatDateTimeLabel } from "~/utils/format";
import { errorMessage } from "~/utils/errorMessage";

definePageMeta({
  layout: "studio",
  middleware: "auth",
});

const authStore = useAuthStore();
const message = useMessage();
const dialog = useDialog();
const revokingId = ref<string | null>(null);
const { data, pending, error, refresh } = await useAsyncData("studio-user-sessions", () =>
  getUserSessions({ page: 1, limit: 20 }),
);

function requestRevoke(id: string, isCurrent: boolean) {
  if (revokingId.value) return;
  confirmDestructive(dialog, {
    title: isCurrent ? "下线当前设备" : "下线设备",
    content: isCurrent
      ? "下线当前设备会立即退出登录并清理本地登录态。确定继续？"
      : "下线后该设备需要重新登录。确定下线？",
    confirmText: isCurrent ? "下线并退出" : "下线",
    onConfirm: () => performRevoke(id, isCurrent),
  });
}

async function performRevoke(id: string, isCurrent: boolean) {
  if (revokingId.value) return;
  revokingId.value = id;
  try {
    await revokeUserSession(id);
    message.success(isCurrent ? "当前设备已下线，即将清理本地登录状态" : "设备已下线");
    if (isCurrent) {
      authStore.clearSession();
      await navigateTo("/");
      return;
    }
    await refresh();
  } catch (err) {
    message.error(errorMessage(err, "下线设备失败"));
  } finally {
    revokingId.value = null;
  }
}

useSeoMeta({
  title: "个人中心 - 登录设备",
});
useNoIndexPage();
</script>

<template>
  <div class="page-stack">
    <section class="studio-list-card">
      <div class="studio-toolbar">
        <div>
          <h1 class="section-title">登录设备</h1>
          <div class="muted mt-1 text-sm tabular-nums">共 {{ data?.count ?? 0 }} 台登录设备</div>
        </div>
        <NButton quaternary size="small" :loading="pending" :disabled="pending" @click="refresh()">
          刷新设备
        </NButton>
      </div>

      <div v-if="pending && !data?.list.length" class="mt-4">
        <LoadingSkeleton :rows="3" variant="card" label="正在读取登录设备" />
      </div>

      <div v-else-if="error && !data?.list.length" class="mt-4 flex flex-wrap items-center justify-between gap-3 rounded-card border border-line p-4" role="alert">
        <span class="text-sm text-ink-muted">登录设备列表暂时加载失败，请稍后重试。</span>
        <NButton quaternary size="small" @click="refresh()">重新加载</NButton>
      </div>

      <NList v-else-if="data?.list.length" class="mt-4">
        <NListItem v-for="item in data?.list" :key="item.id">
          <NThing :title="item.device" :description="item.addr || item.ip">
            <template #header-extra>
              <div class="flex flex-wrap items-center gap-2">
                <NTag size="small" class="font-mono tabular-nums">{{ item.ip }}</NTag>
                <NTag v-if="item.device_type === 'mobile'" size="small">手机</NTag>
                <NTag v-else-if="item.device_type === 'tablet'" size="small">平板</NTag>
                <NTag v-if="item.is_current" size="small" type="success">当前设备</NTag>
              </div>
            </template>
            <template #footer>
              <div class="studio-list-meta tabular-nums">
                <span>首次登录 {{ formatDateTimeLabel(item.first_seen_at) }}</span>
                <span v-if="item.last_seen_at">最近活跃 {{ formatDateTimeLabel(item.last_seen_at) }}</span>
                <span>累计登录 {{ item.login_count }} 次</span>
              </div>
            </template>
          </NThing>
          <template #suffix>
            <NButton
              quaternary
              size="small"
              :loading="revokingId === item.id"
              :disabled="revokingId !== null"
              @click="requestRevoke(item.id, item.is_current)"
            >
              {{ item.is_current ? "下线当前设备" : "下线设备" }}
            </NButton>
          </template>
        </NListItem>
      </NList>
      <StudioEmptyState
        v-else
        title="还没有登录设备"
        description="当前没有可管理的登录设备。"
        class="mt-5"
      />
    </section>
  </div>
</template>
