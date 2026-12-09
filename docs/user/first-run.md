# 首次运行

安装器会启动交互设置。也可以在终端中运行 `pih setup`。直接运行 `pih` 时，如果缺少连接选择或默认模型，它也会进入设置。

1. 在 `Use SSH proxy for Pi?` 提示中选择连接方式。直接连接选 `no`。需要 SSH 隧道时选 `yes`，输入 SSH 主机、端口和用户。首次设置有时会询问是否沿用已有的 SSH 配置。
2. pih 准备托管 Pi，然后检查模型凭据。若已有可用模型，它会跳过凭据设置。否则选择 Pi 登录或添加 provider 包，按所选提供商的提示登录或输入 API key。经 SSH 代理登录时，按终端提示使用配置了该代理的浏览器。
3. 在可用模型中选择默认模型，再从该模型支持的级别中选择思考级别。选 `0` 跳过默认模型设置。

当前版本预留了推荐配置步骤，因没有可应用的推荐项而跳过提示。

完成后，在项目目录运行 `pi` 开始会话。也可以运行 `pih run --` 启动托管 Pi。运行 `pih` 浏览已经保存的会话。

## 使用 provider 包

设置时可填入清单地址，也可稍后运行：

```sh
pih provider add 'https://example.com/provider/manifest.json'
```

把示例地址换成实际包地址。也可用 HTTPS Git 仓库地址（`git+https://` 形式或带 `.git` 后缀），`manifest.json` 位于仓库根目录。添加时先核对目标来源，再批准并按提示提供凭据。pih 可从清单声明的本机来源导入密钥，也可在终端提示输入且不回显。

密钥保存在 `config.sqlite` 旁的 `secrets.sqlite` 中。Pi 的 `models.json` 保存 `!pih secret get <name>` 形式的引用。批准的来源由协议、主机和端口组成，请求只能把包的密钥发给已批准的来源。包下载和包管理的 provider 请求会拒绝重定向。

运行 `pih provider status <provider>` 查看已安装包的状态，运行 `pih provider sync <provider>` 同步。用包的 provider 名替换 `<provider>`。如果包需要额外来源，同步会在验证凭据前停止，`status` 会显示原因。
