import { createDiscreteApi } from 'naive-ui'

// 组件外（如路由守卫、请求封装）使用的全局消息 / 确认框。
export const { message, dialog, notification, loadingBar } = createDiscreteApi([
  'message',
  'dialog',
  'notification',
  'loadingBar',
])

export function errorText(err: unknown): string {
  if (err instanceof Error) return err.message
  if (typeof err === 'string') return err
  return '请求失败，请稍后重试'
}

export function showError(err: unknown) {
  message.error(errorText(err), { duration: 4000 })
}
