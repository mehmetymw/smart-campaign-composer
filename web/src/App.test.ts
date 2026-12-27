import { mount } from '@vue/test-utils'
import { expect, test } from 'vitest'
import App from './App.vue'

test('shows the product name', () => {
  expect(mount(App).text()).toContain('Smart Campaign Composer')
})
