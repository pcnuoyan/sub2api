import { afterEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import RequestRecordPagination from '../components/RequestRecordPagination.vue'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
const wrappers: Array<{ unmount: () => void }> = []
function mountPagination(overrides: Partial<{ page: number; total: number; totalPages: number; pageSize: number; loading: boolean }> = {}) {
  const wrapper = mount(RequestRecordPagination, {
    props: { page: 1, total: 400, totalPages: 20, pageSize: 20, loading: false, ...overrides },
    global: { stubs: { Icon: true } },
  })
  wrappers.push(wrapper)
  return wrapper
}
afterEach(() => wrappers.splice(0).forEach(wrapper => wrapper.unmount()))

describe('内容记录页码导航', () => {
  it('开头显示 1～5 和末页，中间显示五个近邻页与首尾，省略号不可点击', async () => {
    const wrapper = mountPagination()
    const pageNumbers = () => wrapper.findAll('[data-page]').map(item => Number(item.attributes('data-page')))
    expect(pageNumbers()).toEqual([1, 2, 3, 4, 5, 20])
    expect(wrapper.get('[aria-current="page"]').text()).toBe('1')
    expect(wrapper.get('.page-ellipsis').element.tagName).toBe('SPAN')
    await wrapper.get('[data-page="5"]').trigger('click')
    expect(wrapper.emitted('page')).toEqual([[5]])
    await wrapper.setProps({ page: 10 })
    expect(pageNumbers()).toEqual([1, 8, 9, 10, 11, 12, 20])
    expect(wrapper.findAll('.page-ellipsis')).toHaveLength(2)
    await wrapper.setProps({ page: 20 })
    expect(pageNumbers()).toEqual([1, 16, 17, 18, 19, 20])
    expect(wrapper.get('[aria-label="requestRecords.next"]').attributes('disabled')).toBeDefined()
  })

  it('小页数完整显示，空结果不能翻页和跳转', async () => {
    const wrapper = mountPagination({ total: 140, totalPages: 7 })
    expect(wrapper.findAll('[data-page]').map(item => item.text())).toEqual(['1', '2', '3', '4', '5', '6', '7'])
    expect(wrapper.find('.page-ellipsis').exists()).toBe(false)
    await wrapper.setProps({ total: 0, totalPages: 0 })
    expect(wrapper.findAll('[data-page]')).toHaveLength(0)
    expect(wrapper.get('[aria-label="requestRecords.previous"]').attributes('disabled')).toBeDefined()
    expect(wrapper.get('[aria-label="requestRecords.next"]').attributes('disabled')).toBeDefined()
    expect(wrapper.get('.jump-input').attributes('disabled')).toBeDefined()
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('page')).toBeUndefined()
  })

  it('任意有效整数可以跳转，非法和越界页码不发出查询，支持每页数量选择', async () => {
    const wrapper = mountPagination()
    const input = wrapper.get('.jump-input')
    for (const invalid of ['', '0', '21', '2.5', '1e1', 'abc', '-1']) {
      await input.setValue(invalid)
      await wrapper.get('form').trigger('submit')
    }
    expect(wrapper.emitted('page')).toBeUndefined()
    await input.setValue('12')
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('page')).toEqual([[12]])
    await wrapper.get('.page-size').setValue('50')
    expect(wrapper.emitted('pageSize')).toEqual([[50]])
    await wrapper.setProps({ page: 12 })
    expect((input.element as HTMLInputElement).value).toBe('12')
    await wrapper.setProps({ page: 2 })
    expect((input.element as HTMLInputElement).value).toBe('2')
  })

  it('请求中禁用页码、跳转和每页数量，避免重复查询', async () => {
    const wrapper = mountPagination({ loading: true })
    expect(wrapper.findAll('button, input, select').every(control => control.attributes('disabled') !== undefined)).toBe(true)
    await wrapper.get('[data-page="5"]').trigger('click')
    await wrapper.get('.jump-input').setValue('12')
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('page')).toBeUndefined()
    expect(wrapper.emitted('pageSize')).toBeUndefined()
  })
})
