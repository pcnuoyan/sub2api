import { afterEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises, mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { useAuthStore } from '@/stores/auth'
import AppSidebar from '@/components/layout/AppSidebar.vue'
import App from '@/App.vue'
import router from '@/router'

const getCurrentUser = vi.hoisted(() => vi.fn())
vi.mock('@/api', () => ({ authAPI: { getCurrentUser, logout: vi.fn() } }))
vi.mock('@/api/setup', () => ({ getSetupStatus: async () => ({ needs_setup: false }) }))
vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ cachedPublicSettings: { subscription_enabled: false }, fetchPublicSettings: vi.fn() })
}))
vi.mock('@/stores/adminSettings', () => ({ useAdminSettingsStore: () => ({ customMenuItems: [], fetch: vi.fn() }) }))
vi.mock('@/stores/adminCompliance', () => ({
  useAdminComplianceStore: () => ({ initialized: true, fetchStatus: async () => undefined, reset: vi.fn() })
}))
vi.mock('@/stores', async () => ({
  ...await import('@/stores/auth'),
  ...await import('@/stores/app'),
  ...await import('@/stores/adminSettings'),
  ...await import('@/stores/adminCompliance'),
  useSubscriptionStore: () => ({ clear: vi.fn() }),
  useOnboardingStore: () => ({}),
  useAnnouncementStore: () => ({ fetchAnnouncements: vi.fn(), reset: vi.fn() })
}))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/router/title', () => ({ resolveRouteDocumentTitle: () => 'Test' }))
vi.mock('@/composables/useRoutePrefetch', () => ({ useRoutePrefetch: () => ({ triggerPrefetch: vi.fn() }) }))
vi.mock('@/composables/useBatchImageAccess', () => ({
  useBatchImageAccess: () => ({ canUseBatchImage: { value: false }, refreshBatchImageAccess: vi.fn() })
}))
vi.mock('@/views/admin/DashboardView.vue', () => ({ default: { template: '<div>dashboard</div>' } }))
vi.mock('@/views/admin/AccountModelTestView.vue', () => ({ default: { template: '<div>model test</div>' } }))
vi.mock('@/features/request-records/RequestRecordsView.vue', () => ({ default: { template: '<div>records</div>' } }))
vi.mock('@/features/request-records/RequestTurnDetailView.vue', () => ({ default: { template: '<div>turn</div>' } }))
vi.mock('@/components/common/VersionBadge.vue', () => ({ default: {} }))
vi.mock('@/components/common/Toast.vue', () => ({ default: {} }))
vi.mock('@/components/common/NavigationProgress.vue', () => ({ default: {} }))
vi.mock('@/components/admin/AdminComplianceDialog.vue', () => ({ default: {} }))
vi.mock('@/components/common/AnnouncementPopup.vue', () => ({ default: {} }))

afterEach(() => {
  localStorage.clear()
  vi.restoreAllMocks()
})

describe('管理员受控菜单', () => {
  it('直达详情等待本人权限，两种模式下菜单、父子路由和撤权跳转保持一致', async () => {
    vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
    const pinia = createPinia()
    setActivePinia(pinia)
    const store = useAuthStore()
    const admin = { id: 7, role: 'admin' }
    localStorage.setItem('auth_token', 'admin-session')
    localStorage.setItem('auth_user', JSON.stringify({ ...admin, admin_menu_permissions: ['account_model_test'] }))
    let resolveProfile!: (value: unknown) => void
    getCurrentUser.mockReturnValueOnce(new Promise(resolve => { resolveProfile = resolve }))
    const records = '/admin/request-records'
    const tests = '/admin/account-model-test'
    const first = router.push(records + '/turns/17')
    await flushPromises()
    expect(getCurrentUser).toHaveBeenCalledOnce()
    expect(store.hasAdminMenuPermission('account_model_test')).toBe(false)
    resolveProfile({ data: { ...admin, admin_menu_permissions: ['request_records'] } })
    await first
    expect(router.currentRoute.value.path).toBe(records + '/turns/17')

    const global = {
      plugins: [pinia, router],
      stubs: { VersionBadge: true, Toast: true, NavigationProgress: true, AdminComplianceDialog: true, AnnouncementPopup: true }
    }
    const app = mount(App, { global })
    const sidebar = mount(AppSidebar, { global })
    const hasLink = (path: string) => sidebar.find(`a[href="${path}"]`).exists()
    try {
      expect(hasLink(records)).toBe(true)
      expect(hasLink(tests)).toBe(false)
      expect(hasLink('/admin/usage')).toBe(true)
      await router.push(tests)
      expect(router.currentRoute.value.path).toBe('/admin/dashboard')
      await router.push(records)
      expect(app.text()).toContain('records')

      getCurrentUser.mockResolvedValueOnce({ data: { ...admin, run_mode: 'simple', admin_menu_permissions: ['account_model_test'] } })
      await store.refreshUser()
      await flushPromises()
      expect(router.currentRoute.value.path).toBe('/admin/dashboard')
      expect(hasLink(records)).toBe(false)
      expect(hasLink(tests)).toBe(true)
      for (const path of [records, records + '/123', records + '/turns/456']) {
        await router.push(path)
        expect(router.currentRoute.value.path).toBe('/admin/dashboard')
      }

      await router.push(tests)
      expect(app.text()).toContain('model test')
      window.dispatchEvent(new CustomEvent('admin-menu-forbidden', { detail: 'account_model_test' }))
      await nextTick()
      expect(app.text()).not.toContain('model test')
      await flushPromises()
      expect(hasLink(tests)).toBe(false)
      expect(router.currentRoute.value.path).toBe('/admin/dashboard')
    } finally {
      sidebar.unmount()
      app.unmount()
      await store.logout()
    }
  })
})
