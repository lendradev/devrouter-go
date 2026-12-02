<script lang="ts">
  // Port of the toast stack in upstream DashboardLayout.js.
  import { notifications, type NotificationType } from '../notifications'

  function toastStyle(type: NotificationType): { wrapper: string; icon: string } {
    if (type === 'success') {
      return {
        wrapper: 'border-success/30 bg-success/10 text-success-text',
        icon: 'check_circle',
      }
    }
    if (type === 'error') {
      return {
        wrapper: 'border-danger/30 bg-danger/10 text-danger-text',
        icon: 'error',
      }
    }
    if (type === 'warning') {
      return {
        wrapper: 'border-warning/30 bg-warning/10 text-warning-text',
        icon: 'warning',
      }
    }
    return {
      wrapper: 'border-info/30 bg-info/10 text-info-text',
      icon: 'info',
    }
  }
</script>

<div class="fixed top-4 right-4 z-[80] flex w-[min(92vw,380px)] flex-col gap-2">
  {#each $notifications as n (n.id)}
    {@const style = toastStyle(n.type)}
    <div class="rounded-lg border px-3 py-2 shadow-[var(--shadow-elevated)] {style.wrapper}">
      <div class="flex items-start gap-2">
        <span class="material-symbols-outlined text-[18px] leading-5">{style.icon}</span>
        <div class="min-w-0 flex-1">
          {#if n.title}<p class="text-xs font-semibold mb-0.5">{n.title}</p>{/if}
          <p class="text-xs whitespace-pre-wrap break-words">{n.message}</p>
        </div>
        {#if n.dismissible}
          <button
            type="button"
            onclick={() => notifications.removeNotification(n.id)}
            class="text-current/70 hover:text-current cursor-pointer"
            aria-label="Dismiss notification"
          >
            <span class="material-symbols-outlined text-[16px]">close</span>
          </button>
        {/if}
      </div>
    </div>
  {/each}
</div>
