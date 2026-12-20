# Contributing to RST AI Fabric

[中文](#参与贡献)

Bug reports, feature requests and pull requests are welcome.

- **Security issues** go to the private channel in [SECURITY.md](SECURITY.md), not to public issues.
- For anything bigger than a small fix, open an issue first so we can agree on the approach before you spend time on it.
- Enterprise features are developed outside this repository. Pull requests here change the open-source core only. We
  apply an accepted pull request to our development repository, and it appears here with the next release, with you
  credited as its author in the commit message.

## Development

You need Go (the version in `go.mod`), Node.js 22 with pnpm, and Docker. How to start the gateway and the console is in
the [README](README.md#development).

```bash
docker run -d --name fabric-test -e POSTGRES_PASSWORD=test -e POSTGRES_DB=fabric_test -p 5433:5432 postgres:17-alpine
export RST_FABRIC_TEST_DATABASE_URL='postgres://postgres:test@127.0.0.1:5433/fabric_test?sslmode=disable'
scripts/verify.sh        # vet, Go tests, console type check, lint and unit tests
```

Without `RST_FABRIC_TEST_DATABASE_URL` the tests that need PostgreSQL are skipped. CI runs all of them.

## Pull requests

- Keep each pull request to one change, and describe what changed, why, and how you tested it.
- Commit messages follow `<type>: <description>`, where type is one of `feat`, `fix`, `refactor`, `docs`, `test`,
  `chore`, `perf`, `ci`.
- New source files start with the SPDX header (`node scripts/spdx.mjs` adds it).
- Console texts exist in Chinese and English (`web/src/lib/i18n`), and so do API error messages (`internal/api/i18n.go`).
- If you used an AI tool to write part of the change, review it as your own work and mention it in the description.

## Contributor License Agreement

Before we can accept your first pull request, you need to sign the [Contributor License Agreement](CLA.md); the pull
request shows how. It covers all your future contributions. If you contribute for your employer, your organization signs
once (Section 8 of the CLA).

Why a CLA: the core is licensed under the AGPL-3.0, and Reallysec also offers it under a commercial license. The CLA lets
us include your contribution in both. You keep the copyright in your work.

---

## 参与贡献

欢迎提交缺陷报告、功能建议和拉取请求（PR）。

- **安全问题**请按 [SECURITY.md](SECURITY.md) 私下报告，不要发公开 issue。
- 小修小改以外的改动，请先开 issue 讨论方案。
- 企业版功能不在本仓库开发，这里的 PR 只改开源核心。接受的 PR 会先应用到我们的开发仓库，再随下一个版本出现在这里，提交说明里会注明你是作者。
- 开发环境见 [README](README.zh-CN.md#开发)。提 PR 前运行 `scripts/verify.sh`；需要 PostgreSQL 的测试要设置
  `RST_FABRIC_TEST_DATABASE_URL`（见上），没设会跳过，CI 会全部运行。
- 每个 PR 只做一件事，写清改了什么、为什么、怎么测的；提交信息格式 `<type>: <描述>`；新源码文件带 SPDX 文件头
  （`node scripts/spdx.mjs` 会自动加）；控制台文案和接口错误信息都要有中英文；用了 AI 工具的部分请当作自己的代码审过，并在描述里说明。
- **首次贡献前需签署[《贡献者许可协议》](CLA.md)**，签署方式见 PR 页面，签一次即可覆盖以后的所有贡献；代表单位贡献的，由单位签署一次
  （CLA 第八条）。核心以 AGPL-3.0 开源，同时以商业许可提供，CLA 让我们能在两种许可下使用你的贡献，著作权仍归你所有。
