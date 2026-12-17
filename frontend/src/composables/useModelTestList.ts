import { computed, reactive, shallowRef, watch, type Ref } from 'vue'
import type { AccountListItem } from '@/types'
import type { ModelTestJob } from '@/api/admin/accountModelTest'
import {
  firstModelTestExpiryAt, modelTestExpiryState, filterAndSortTestAccounts, modelTestPlanOptions,
  MODEL_TEST_PAGE_SIZE, MODEL_TEST_PAGE_SIZES, type ModelTestScope, type ModelTestSort
} from '@/utils/accountModelTest'

const sizeKey = 'admin:account-model-test:page-size'

function initialPageSize() {
  try {
    const saved = Number(localStorage.getItem(sizeKey))
    if (MODEL_TEST_PAGE_SIZES.includes(saved)) return saved
  } catch { /* 存储不可用时仍可在当前页面切换。 */ }
  return MODEL_TEST_PAGE_SIZE
}

export function useModelTestList(
  accounts: Readonly<Ref<AccountListItem[]>>,
  results: Readonly<Ref<ReadonlyMap<number, ModelTestJob>>>,
  now: Readonly<Ref<number>>
) {
  const filters = reactive({ search: '', platform: '', type: '', plan: '', status: '' })
  const scope = shallowRef<ModelTestScope>('all')
  const sort = shallowRef<ModelTestSort>('recent')
  const page = shallowRef(1)
  const pageSize = shallowRef(initialPageSize())
  const platforms = computed(() => [...new Set(accounts.value.map(account => account.platform))].sort())
  const types = computed(() => [...new Set(accounts.value.map(account => account.type))].sort())
  const plans = computed(() => modelTestPlanOptions(accounts.value))
  const filterCount = computed(() => [filters.platform, filters.type, filters.plan, filters.status].filter(Boolean).length)

  // 卡片的计时器逐秒更新，但不需要逐秒重新排序整个账号池。
  const sorted = computed(() => filterAndSortTestAccounts(accounts.value, results.value, filters, sort.value))
  // 仅在账号快照更新时解析订阅日期，不让逐秒计时反复解析全部账号的时间字符串。
  const deadlines = computed(() => new Map(accounts.value.map(account => [account.id, firstModelTestExpiryAt(account)])))
  const groups = computed(() => {
    const groups: Record<ModelTestScope, AccountListItem[]> = { all: sorted.value, soon: [], expired: [] }
    const timestamp = now.value
    const byId = deadlines.value
    for (const account of sorted.value) {
      const state = modelTestExpiryState(byId.get(account.id) ?? null, timestamp)
      if (state === 'soon' || state === 'expired') groups[state].push(account)
    }
    return groups
  })
  const scoped = computed(() => groups.value[scope.value])
  const visible = computed(() => scoped.value.slice((page.value - 1) * pageSize.value, page.value * pageSize.value))

  watch([filters, scope, sort, pageSize], () => { page.value = 1 })
  watch(pageSize, size => {
    try { localStorage.setItem(sizeKey, String(size)) } catch { /* 仅在本页生效。 */ }
  })
  watch(() => scoped.value.length, length => {
    page.value = Math.min(page.value, Math.max(1, Math.ceil(length / pageSize.value)))
  })

  return { filters, filterCount, platforms, types, plans, scope, sort, groups, scoped, page, pageSize, visible }
}
