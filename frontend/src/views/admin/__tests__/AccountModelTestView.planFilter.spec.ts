import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import AccountModelTestView from '../AccountModelTestView.vue'

const { listAccounts } = vi.hoisted(() => ({ listAccounts: vi.fn() }))
vi.mock('@/api/admin/accounts', () => ({ list: listAccounts, default: { list: listAccounts } }))
vi.mock('@/api/admin/accountModelTest', () => ({
  accountModelTestAPI: {
    listPresets: vi.fn().mockResolvedValue([]),
    listJobs: vi.fn().mockResolvedValue([]),
    getResults: vi.fn().mockResolvedValue({ results: [], cleared_at: null })
  }
}))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 1 } }) }))
vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key })
}))

it('从第二页按套餐筛选后返回第一页，卡片与选择框显示同一档位，清除后恢复全部账号', async () => {
  const items = Array.from({ length: 35 }, (_, i) => ({
    id: i + 1, name: `Account ${i + 1}`, platform: 'openai', type: 'oauth', status: 'active',
    credentials: { plan_type: i < 5 ? 'plus' : 'promax' }
  }))
  listAccounts.mockResolvedValue({ items, total: items.length, page: 1, pages: 1, page_size: 100 })
  const wrapper = mount(AccountModelTestView, { global: { stubs: {
    AppLayout: { template: '<main><slot /></main>' }, Icon: true, ModelTestControls: true, ConfirmDialog: true
  } } })

  try {
    await flushPromises()
    await wrapper.get('button[aria-label="pagination.next"]').trigger('click')
    expect(wrapper.get('article').attributes('data-account-id')).toBe('26')

    const filter = wrapper.get<HTMLSelectElement>('select[aria-label="admin.accountModelTest.plan"]')
    const pro500 = Array.from(filter.element.options).find(option => option.text === 'Pro 500')
    expect(pro500).toBeDefined()
    await filter.setValue(pro500!.value)
    expect(wrapper.get('article').attributes('data-account-id')).toBe('6')
    expect(wrapper.get('article').text()).toContain('Pro 500')
    expect(wrapper.findAll('article')).toHaveLength(25)
    expect(Array.from(filter.element.options, option => option.text)).toContain('Plus')

    await filter.setValue('')
    expect(wrapper.get('article').attributes('data-account-id')).toBe('1')
    expect(wrapper.get('article').text()).toContain('Plus')
    expect(listAccounts).toHaveBeenCalledTimes(1)
  } finally {
    wrapper.unmount()
  }
})
