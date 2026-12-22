# 前端结构与制作规范

调研日期：2026-12-23

## 调研结论

参考 MDN 的 Web 标准模型与模块文档：

- <https://developer.mozilla.org/en-US/docs/Learn_web_development/Getting_started/Web_standards/The_web_standards_model>
  - 推荐将内容（HTML）、样式（CSS）和行为（JavaScript）分离到不同文件，便于维护、理解和协作。
- <https://developer.mozilla.org/en-US/docs/Learn_web_development/Getting_started/Environment_setup/Dealing_with_files>
  - 常见项目结构：`index.html` + 样式目录 + 脚本目录 + 资源目录。
- <https://developer.mozilla.org/en-US/docs/Web/JavaScript/Guide/Modules>
  - 较大脚本按职责拆分成多个独立文件；本项目使用无构建步骤的经典脚本按依赖顺序加载，保持单二进制 `go:embed` 部署方式不变。

## RouterVPN 约定

```
web/
  index.html                 页面语义骨架，只保留 DOM 和外部资源引用
  assets/
    css/
      tokens.css             主题变量与基础重置
      layout.css             控件、应用外壳、侧栏与顶栏
      components.css         面板、表格、抽屉、弹窗、表单等组件样式
      responsive.css         响应式断点
      ui-enhancements.css    后续 UI 优化与局部覆盖
    js/
      theme-init.js          <head> 中提前恢复主题，避免首屏闪烁
      core.js                状态、工具函数、API/鉴权、路由、全局加载、问题提示横幅
      dashboard.js           历史趋势、概览仪表、资源卡、Canvas 图表
      views.js               各页面渲染：用户/计费/服务/连接/日志/设置
      drawer.js              用户与规则抽屉、表单提交动作
      main.js                全局事件委托、轮询与 DOMContentLoaded 启动
```

## 约束

- 不在 HTML 中写内联 `<script>` 或 `<style>`；样式放 `assets/css/`，行为放 `assets/js/`。
- 脚本保持执行顺序：`theme-init.js` → `core.js` → `dashboard.js` → `views.js` → `drawer.js` → `main.js`。
- Go 端使用 `//go:embed web` 嵌入静态资源，`/assets/` 由 `handleIndex` 读取嵌入文件系统；CSP 为 `script-src 'self'`，样式仍需 `style-src 'self' 'unsafe-inline'` 以兼容现有模板内联样式属性。
- 新增页面逻辑优先放入对应的职责文件；跨文件共享的辅助函数放 `core.js`，事件绑定集中在 `main.js`。
- 修改前端后必须重建二进制（前端文件通过 `go:embed` 编入），再部署验证。
