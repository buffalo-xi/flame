import { ref } from 'vue'
import apiConfig from '../../config/api.js'
import { api } from '../../config/api.js'

/**
 * 服务凭证列表（svc_auth_bindings，API Key 与 OAuth 共用接口）。
 *
 * module 级单例：绑定只能在本 tab 里创建/刷新，切换 tab 时统一走这一份数据，
 * 避免各 tab 各自持有一份互相看不到的列表。
 */
const apikeyBindings = ref([])
const oauthBindings = ref([])
const bindingLoading = ref(false)

/** 拉两组绑定；showSecret 是纯前端状态，刷新后默认隐藏 */
export const loadBindings = async () => {
  bindingLoading.value = true
  try {
    // 两组各自容错：一组读不到不影响另一组（列表是辅助信息，失败只记日志）
    const [ak, oa] = await Promise.all([
      api.request(apiConfig.admin.svcAuthBindings.list('apikey')).catch(() => null),
      api.request(apiConfig.admin.svcAuthBindings.list('oauth')).catch(() => null)
    ])
    if (ak?.data) apikeyBindings.value = (ak.data.items || []).map((b) => ({ ...b, showSecret: false }))
    if (oa?.data) oauthBindings.value = oa.data.items || []
  } catch (e) {
    console.error('failed to load bindings:', e)
  } finally {
    bindingLoading.value = false
  }
}

export function useBindings() {
  return { apikeyBindings, oauthBindings, bindingLoading, loadBindings }
}
