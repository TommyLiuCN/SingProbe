# Playwright 端到端验收

在项目根目录按主 README 构建含前端资源的 `bin/singprobe`。测试使用 Node.js 22.18 或更新版本。

```sh
cd e2e
npm ci
# 若系统未安装 Chromium，安装与锁文件版本匹配的浏览器
npx playwright install chromium
npm test
```

默认优先使用 Playwright 配套浏览器，也可以直接使用系统的 `/usr/bin/chromium`。设置 `PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH` 可指定其他已安装的 Chromium。Linux CI 若缺少浏览器系统库，使用 `npx playwright install --with-deps chromium`。

测试进程会在环回地址选择临时高位端口，使用 `e2e/test-results/` 下的隔离 SQLite 数据库。演示实例供同一进程的多个案例使用。每个生产模式案例都有单独的新实例和随机管理员密码。退出时停止所启动的控制端，并清除本次创建的临时数据库。没有任何测试依赖正在运行的开发服务、实际 VPS、通知渠道或真实密钥。

- 桌面与移动布局用 Chromium 验收。浏览器时区设为 UTC，以便发现误用本地时区的情况。移动视口模拟不覆盖真机操作系统差异。
- 浏览器的页面请求仅允许环回地址与本地生成的数据。测试中注册的目标只参与本地授权流程，不启动外部网络测试。
- 默认不保存截图、视频或 trace，以防一次性密钥被记录。人工排查生产模式流程时也请避免上传包含凭据的调试产物。
- 可运行 `npm test -- --list` 检查测试发现，或以 `npm test -- --grep '演示模式'` 单独运行相关案例。
- 在 Linux 上运行 `npm test -- --grep '生产模式从登录到登记|独立 Linux 探针'` 可单独验证节点管理和探针接入。换钥用例会原子替换临时密钥文件，等待同一探针进程在下一次心跳时重新认证，并检查吊销、重新发放及删除后的状态。
