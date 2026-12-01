// 导入API基础路径
import { apiBase } from './base.js';
import { createClient } from '../../net/client.js';
import { getToken } from '../utils/auth.js';

// 导入各个模块的API配置
// import sysApi from './sys.js';
// import qcApi from './qc.js';
import adminApi from './admin.js';
import serviceApi from './service.js';

// 构建完整的API配置
const apiConfig = {
  // API基础路径
  baseUrl: apiBase,

  // 登录API
  login: `${apiBase}/admin/login`,

  // // 系统模块API
  // sys: sysApi,

  // // 质检模块API
  // qc: qcApi,

  // 管理模块API
  admin: adminApi,
  
  // 服务模块API
  service: serviceApi,
};

export default apiConfig;

/**
 * The tenant-side request client.
 *
 * It lives here because every tenant module already imports this file for the endpoint list, and there must
 * be exactly one instance: a second one would mean a second idea of what a failed response looks like —
 * which is how fifteen screens ended up testing response.ok before reading the body. See src/net/client.js.
 *
 * onUnauthorized is deliberately unset: a 401 in the workbench shows an error, it does not drop the session.
 */
export const api = createClient({ getToken });
