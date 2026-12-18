# WP5 发布运维事项

- Android 发布前人工从上一正式版本的 APK 独立核验签名证书 SHA-256，设置仓库变量 `ANDROID_RELEASE_CERT_SHA256` 为 64 位十六进制（无冒号）。工作流将当前 APK 的唯一签名者与该固定值比较，并拒绝 Android Debug 证书。首次发布和密钥轮换必须经过独立审批、验证安装兼容性并更新固定值；此步骤不是自动查询上次 release。
- Windows 发布需要 `WINDOWS_CERTIFICATE_PFX`；移动发布分别需要 Android keystore 或 iOS App Store Connect 签名凭证。发布 job 不接收这些秘密。请检查历史 CI 日志是否泄露 PFX 密码，并按需轮换凭证；签名工具仍通过命令行接收密码，本机进程列表风险留待证书存储/签名服务改造。
- 在 GitHub 为发布 job 配置环境保护和 required reviewers（需仓库管理员操作）。正式发布前在隔离平台验证 Windows 签名和 ZIP、Android 证书与 APK、iOS 导出签名及 TestFlight；不要将 dev 产物上传到更新 release。
- macOS 发布 job、更新资产自动化及其运维验证是独立工作项，不在本次添加。手动正式打包须设置 `RELEASE_REQUIRE_SIGNING=1`、Developer ID 与 notarization 凭证；缺少任一项或验证失败即停止。默认本地构建的文件名带 `dev-`。
- 桌面 `cove-serve` Windows ZIP 是无头工具而非 Cove 更新资产，目前不经 Authenticode 签名；如要将其纳入签名发布策略，需另行增加 Windows 签名构建及验证。
- SHA-256 只提供发布资产完整性，不提供独立于 GitHub 的发布者身份认证；Ed25519 更新元数据签名留待 v2。
