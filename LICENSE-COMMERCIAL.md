# RST AI Fabric Enterprise Edition — Commercial License Agreement

Version 1.0 · Applies from the first version of the Software that is delivered
with it (a paid License whose Subscription Term began earlier remains under the
terms agreed for it until that term ends)

The core of RST AI Fabric is open-source software licensed under the GNU Affero
General Public License, version 3 only (the "AGPL"), and published at
https://github.com/Reallysec/RST-AI-Fabric. This Agreement governs the RST AI Fabric
Enterprise Edition. It does not govern, and does not restrict, your use of the
open-source core under the AGPL (see Section 2).

This Commercial License Agreement (the "Agreement") is between Anhui Reallysec
Information Technology Ltd. (安徽斯普朗克信息技术有限公司, "Reallysec") and the
individual or entity that installs or uses the Software ("you"). By activating a
License, or by installing or using the Software with one, you agree to this
Agreement. If you do not agree, do not activate a License. If you accept this
Agreement on behalf of an organization, you represent that you have the
authority to bind that organization, and "you" refers to that organization.

If you use RST AI Fabric only as the Community Edition, the AGPL governs your use of
the Open Source Core, and only the paragraph "Enterprise Modules without a
License" in Section 2 applies to the Enterprise Modules that official images
also contain.

**Please read the sections in bold with particular care. They limit Reallysec's
warranties and liability, restrict how you may use the Software, and set out
your responsibilities, including when you serve your own customers with it.**

## 1. Definitions

- **"Software"** means the RST AI Fabric Enterprise Edition in the form delivered
  by Reallysec, including container images, the Enterprise Modules, the GPU
  node agent, the upgrade helper, deployment files, documentation, and any updates Reallysec provides.
- **"Open Source Core"** means the source code of RST AI Fabric that Reallysec
  publishes under the AGPL, and object code built from it.
- **"Enterprise Modules"** means the software modules that Reallysec licenses
  only under this Agreement and not under the AGPL, in source or object form.
  They do not include third-party components.
- **"Documentation"** means the user and installation guides Reallysec publishes
  for the Software or delivers with it.
- **"License"** means the license key or license file issued by Reallysec that
  specifies your Edition, feature set, Inference Node count, and term.
- **"Edition"** means the Enterprise edition or a trial, as stated in your
  License. The Community Edition is the Open Source Core used without a License;
  it is licensed under the AGPL, not under this Agreement.
- **"Enterprise Features"** means the features available only under a License,
  including those provided by the Enterprise Modules.
- **"Inference Node"** means each distinct network address (host and port) of an
  enabled upstream of an enabled model in the Software. The Software shows this
  number on its License page and does not block use beyond it. Installations that
  run only as the Community Edition are not counted.
- **"Grace Period"** means three (3) days from the Software's last successful
  contact with Reallysec's license service, or any shorter period stated in
  your License.
- **"Subscription Term"** means the term of a paid License stated in your
  License or Order.
- **"Order"** means the quotation, purchase order, or other document under which
  you acquired the License.
- **"Your Data"** means the requests, model responses, files, credentials,
  logs, usage records, and other data that the Software processes on your behalf.
- **"Your Customers"** means the third parties to whom you provide access to
  models or computing capacity through the Software.

## 2. License Grant

Subject to this Agreement and payment of the applicable fees, Reallysec grants
you a non-exclusive, non-transferable, non-sublicensable license, for the term
stated in your License, to install and use the Software for your internal
business operations, with no more Inference Nodes than your License or Order
permits, and limited to the features of your Edition. Your employees and
contractors may use the Software on your behalf; you are responsible for their
compliance with this Agreement.

You may run the Software on your own hardware or on infrastructure that you
control and that a cloud or hosting provider operates on your behalf, provided
the provider does not use the Software for its own purposes.

"Internal business operations" includes giving Your Customers access to models
and computing capacity that you operate or have contracted for, through your own
installation of the Software, including accounts, projects, API keys, and prepaid
balances in it. **You are solely responsible for
the services you provide to Your Customers, for your agreements with them, and
for their use of the Software. You will indemnify Reallysec against claims
brought by Your Customers that arise from those services, except to the extent
the claim is caused by Reallysec's breach of this Agreement.**

A trial License grants the same rights for evaluation only, for the trial period
stated in the License.

**Open Source Core.** The Open Source Core included in the Software remains
available to you under the AGPL, and nothing in this Agreement limits the rights
the AGPL gives you in it. While you hold a paid License, you may instead use the
Open Source Core, as part of the Software and within the scope of this Section,
under this Agreement, in which case the AGPL's obligations do not apply to that
use. That use includes modifying the Open Source Core for your own internal
business operations. You may not modify the Enterprise Modules, and Reallysec is
not obliged to provide their source code.

**Enterprise Modules without a License.** Official images contain the Enterprise
Modules whether or not you have a License. Without a License, the Enterprise
Features stay locked and you use the Open Source Core under the AGPL only. You
may then copy, store, and run the Enterprise Modules, unmodified and with the
Enterprise Features locked, solely as part of an official image. Only this
paragraph, items 1, 2, and 7 of Section 3, and Sections 4, 9.2, 9.3, 11, 15, and
16 apply to those modules, and nothing in this Agreement applies to your use of the
Open Source Core.

## 3. Restrictions

**Except as the AGPL permits for the Open Source Core, you must not, and must
not permit any third party to:**

1. **bypass, disable, tamper with, or interfere with the License checks, the
   license key, or the mechanisms that keep Enterprise Features locked, or use
   any Enterprise Feature that your License does not cover;**
2. **decrypt, decompile, disassemble, or reverse engineer the Enterprise
   Modules, except to the extent applicable law expressly permits despite this
   restriction;**
3. **offer the Software, or a substantial part of its functionality, to third
   parties as a hosted, managed, or software-as-a-service offering, except as
   Section 2 permits for access to models and computing capacity;**
4. **sell, rent, lease, lend, sublicense, distribute, or otherwise transfer the
   Software or the License, except as Reallysec agrees in writing;**
5. **share one License across more Inference Nodes, hosts, or organizations
   than it permits;**
6. **delete, change, or hide any copyright, trademark, or licensing notice in
   the Software, except that you may replace the product name, logo, and colors
   with the branding feature of your Edition;**
7. **use the Enterprise Modules, information obtained from them, or non-public
   technical information that Reallysec provides, to build or help others build
   a product or service that competes with the Software;**
8. **use the Software in violation of applicable law, including export control
   and data protection laws.**

You may run benchmarks and performance tests of the Software. If you publish
the results, you must also publish the Software version, the configuration,
and the test method, so that others can reproduce them.

## 4. Ownership

The Software is licensed, not sold. Reallysec and its licensors retain all right,
title, and interest in and to the Software, including all intellectual property
rights. All rights not expressly granted in this Agreement are reserved. This
Agreement grants no right to use Reallysec's trademarks.

If you provide suggestions or feedback about the Software, Reallysec may use them
without restriction or obligation to you.

## 5. Third-Party Components

The Software includes third-party and open-source components, listed in the
THIRD-PARTY-NOTICES file delivered with the Software. Each is licensed under its
own terms, which govern your use of that component. Nothing in this Agreement
limits your rights under those licenses.

## 6. Data

The Software runs in your environment. Your Data stays under your control, and
you are responsible for it, including under applicable data protection laws.

- **License service.** To activate and validate the License, the Software sends
  Reallysec's license service the license identifier, the product identifier
  and version, a hashed host fingerprint derived from machine identifiers, and,
  on activation, the license key. It does not send Your Data. Without a License, the Software
  does not contact the license service. Offline activation sends nothing.
- **Update checks.** Unless you turn them off, the Software downloads a signed
  release file and a signed model catalog from Reallysec's update site once a
  day, and the release files when you start an online upgrade. These are ordinary
  downloads: the site sees the IP address and the version of the Software that
  makes them, and receives no License information and none of Your Data.
- **Models and other services you configure.** The Software forwards requests,
  which may include Your Data, to the model endpoints, content moderation
  services, MCP servers, notification channels, and log receivers you configure.
  Those are provided by you or your chosen provider under their own terms;
  Reallysec does not receive that data. **Output generated with language models may be
  incomplete or wrong, and the same input may produce different output. A
  qualified person must review such output before you act on it. You are
  responsible for your agreement with the model provider, for the models you
  offer to others, and for complying with the laws that apply to them and to
  sending data to them, including those on generative AI services, personal
  information protection, and cross-border data transfer.**
- **Support access.** If you give Reallysec access to your environment or to
  Your Data for support, Reallysec will use that access only to provide the
  support you requested, will treat Your Data as confidential under Section 12,
  and will not keep copies after the support is complete unless you agree. You
  decide what Reallysec can access, and must remove or mask personal information
  and other sensitive data that the support does not need.

## 7. License Checks, Updates, Support, and Preview Features

**A paid or trial License is checked when it is activated and, for online
activation, periodically afterward. If a check fails and is not resolved within
the Grace Period, or if the License expires or is suspended or revoked, the
Enterprise Features stop working and the Software continues to run without them.
Your Data is not deleted. Settings and records created with Enterprise Features
remain in your database, but those features cannot be used again until a valid
License is applied. In particular, while there is no valid License, prepaid
projects are no longer refused when their balance is used up, a standby gateway
does not take over when the active one fails, and advanced content-safety rules
already in use keep working but can only be turned off.**

Reallysec may provide updates during the term of your License. Updates to the
Open Source Core are published under the AGPL. Support, service levels, and
maintenance are provided only as set out in your Order or a separate support
agreement. Reallysec is not obliged to support or maintain versions other than
the current one, or versions that you or others have modified.

If Reallysec's license service is unavailable, Reallysec may issue a replacement
or offline License so that you can keep using the Enterprise Features. **Reallysec
is not liable for an interruption of the license service that is caused by events
beyond its reasonable control or by your network or environment.**

Features that the Software or the Documentation marks as preview, beta, or
experimental are provided for evaluation. Reallysec may change or remove them
at any time, and Section 9.1 does not apply to them.

## 8. Usage Verification

At Reallysec's written request, no more than once in any twelve (12) month
period, you will provide within thirty (30) days a written statement, signed by
an authorized representative, of the number of Inference Nodes and the Edition
in use. Installations used only as the Community Edition
are not counted. Reallysec may also rely on the activation records held by its
license service. **If the verification shows use beyond your License, you will
pay the applicable fees for the excess use under Reallysec's then-current price
list, and if the excess is more than five percent (5%), you will also reimburse
Reallysec's reasonable costs of the verification.**

## 9. Warranty

### 9.1 Limited warranty

For a paid License, Reallysec warrants that for ninety (90) days after you first
activate a paid License (the "Warranty Period") the Software will perform
substantially as described in the Documentation. **Renewals, upgrades, and
additional Licenses do not start a new Warranty Period.** If the Software does not
perform as warranted, and during the Warranty Period you notify Reallysec with
enough detail to reproduce the problem, Reallysec will use commercially reasonable efforts to correct the Software. If
Reallysec cannot do so within a reasonable time, either party may terminate the
affected License, and Reallysec will refund the prepaid fees for the remainder
of the Subscription Term. **This is your sole and exclusive remedy for breach
of this warranty. You must notify Reallysec within thirty (30) days after you
discover the problem, and in any case within the Warranty Period.** The warranty
does not apply to trial Licenses, preview features, third-party components, or problems that do not occur in the current
version or that are caused by modification, misuse, your configuration, systems
or services that Reallysec does not provide, or an environment the Documentation
does not support.

### 9.2 Disclaimer

**Except for Section 9.1, and to the maximum extent permitted by law, the
Software is provided "as is" and "as available", without warranties of any
kind, express or implied, including warranties of merchantability, fitness for
a particular purpose, and non-infringement. Reallysec does not warrant that the
Software will be error-free or uninterrupted, or that it will detect or block
all personal data, prohibited content, or prompt injection. Output generated with language models may
be inaccurate and must be reviewed before you rely on it. The Software supports,
and does not replace, your own security controls, monitoring, and professional
judgment.**

### 9.3 Your responsibilities

**You are responsible for, and Reallysec is not liable for loss caused by:**

1. **backing up Your Data, and testing backups, updates, and migrations before
   you rely on them in production;**
2. **the configuration of the Software, including accounts, permissions,
   credentials, network exposure, prices, limits, content-safety rules, and
   notification channels;**
3. **actions taken through the Software on your systems, such as starting,
   stopping, or scaling model services or deleting model files, whether a person
   or a rule started them, and the decision to allow such actions to run;**
4. **fees charged by model providers, amounts you charge Your Customers, and
   usage, cost, or balance figures or alerts that are missed, late, or wrong
   because of your configuration or because of systems or services that Reallysec
   does not provide;**
5. **modifications of the Software made by you or for you.**

**The Software is for business use. It is not designed for uses where its failure
could directly cause death, personal injury, or severe physical or environmental
damage, and you must not use it for them.**

**You will indemnify Reallysec against third-party claims that arise from Your
Data, from your modifications of the Software, or from your use of the Software
in breach of this Agreement or the law, except to the extent the claim is caused
by Reallysec's breach of this Agreement.**

## 10. Intellectual Property Indemnity

10.1 If a third party claims that the Software, as delivered by Reallysec and
used in accordance with this Agreement, infringes that party's copyright, or its
patent granted or trademark registered in mainland China, or misappropriates its
trade secret, Reallysec will
defend you against the claim and pay the damages and costs finally awarded
against you, or a settlement that Reallysec approves. This applies only to a
paid License, and only if you (a) notify Reallysec of the claim promptly in
writing, (b) give Reallysec sole control of the defence and any settlement, and
(c) provide reasonable cooperation at Reallysec's expense.

10.2 If the Software is, or Reallysec reasonably believes it may become, the
subject of such a claim, Reallysec may obtain the right for you to keep using
it, modify or replace it so that it no longer infringes while providing
substantially equivalent functionality, or, if neither is commercially
reasonable, terminate the affected License and refund the prepaid fees for the
remainder of the Subscription Term.

10.3 **Reallysec has no obligation under this Section for claims arising from:
third-party and open-source components (Section 5); code in the Open Source Core
contributed by anyone other than Reallysec; Your Data; output generated with
language models; modification of the Software by anyone other than Reallysec;
combination of the Software with products, data, or processes not provided by
Reallysec, where the claim would not exist without the combination; use of a
version other than the current one, where the current one would have avoided
the claim; use after Reallysec has asked you to stop because of the claim; trial
Licenses; or use in breach of this Agreement. If you notify Reallysec late,
Reallysec is not responsible for the part of the loss that the delay caused.**

10.4 **This Section states Reallysec's entire liability, and your exclusive
remedy, for third-party intellectual property claims. Reallysec's obligations
under this Section are subject to Section 11.**

## 11. Limitation of Liability

**To the maximum extent permitted by law, Reallysec is not liable for any
indirect, incidental, special, consequential, or punitive damages, or for any
loss of profits, revenue, data, or business, even if advised of the possibility
of such damages.**

**Reallysec's total cumulative liability arising out of or relating to this
Agreement, under any theory of liability, will not exceed the fees you actually
paid to Reallysec for the Software in the twelve (12) months before the first
event giving rise to a claim. For a trial License this amount is one thousand
Chinese yuan (RMB 1,000). If you use the Enterprise Modules without a License, it
is one hundred Chinese yuan (RMB 100).**

**This limit is a single total for all claims together, not an amount per claim.
It includes Reallysec's obligations under Sections 6, 9.1, 10, and 12, its costs
of defending you, and any refund it pays you. The exclusions and limits in this
Section also protect Reallysec's affiliates, employees, contractors, and
suppliers. You must take reasonable steps to reduce your loss, and Reallysec is
not liable for loss that those steps would have avoided.**

Nothing in this Agreement excludes liability for personal injury caused by
Reallysec, for property damage caused by Reallysec's intent or gross
negligence, or any other liability that cannot be excluded by law.

## 12. Confidentiality

Each party will keep confidential the non-public information that the other
party discloses in connection with this Agreement and that is marked as
confidential or would reasonably be understood to be confidential. The
receiving party will use it only to perform this Agreement or exercise its
rights under it, and will protect it with at least reasonable care. Your Data
that Reallysec receives during support, your License, the Enterprise Modules and
their keys, and non-public pricing are confidential information. This Section
does not apply to information that is or becomes public through no fault of the
receiving party, was already known to it, is independently developed by it, or
must be disclosed by law; in the last case, the receiving party will notify the
other party where the law permits. These obligations end three (3) years after
this Agreement terminates, except that they continue for Your Data while Reallysec
holds it, and for trade secrets, including the Enterprise Modules and their keys,
while they remain trade secrets.

## 13. Term and Termination

This Agreement takes effect when you accept it as described above and continues
until it is terminated. When a paid or trial License expires, the Enterprise
Features stop working under Section 7, and you may keep using the Open Source
Core under the AGPL. **Reallysec may terminate this Agreement if you
breach Section 3 or fail to pay applicable fees and do not cure the breach
within thirty (30) days of notice. If you breach item 1, 2, 4, or 7 of Section 3,
Reallysec may terminate at once by notice. Reallysec may suspend your License
while a payment is more than fifteen (15) days overdue after notice, or while a
breach of Section 3 continues.**

**Fees are not refundable, including on termination for your breach, except where
Section 9.1 or 10.2 provides for a refund or the law requires one. If you breach
Section 3 or fail to pay, you will also pay Reallysec's reasonable costs of
enforcing its rights, including attorneys', investigation, notarization, and
arbitration fees.**

**On termination you must stop using the Enterprise Features and destroy all
copies of the Enterprise Modules, except copies contained in an official image
that you keep under "Enterprise Modules without a License" in Section 2, and
Reallysec may revoke your License.** Termination does not affect your rights in
the Open Source Core under the AGPL. You may keep running the Software for up to
thirty (30) days after termination solely to export Your Data. Sections 2 (the
indemnity for claims by Your Customers, and the paragraph "Enterprise Modules
without a License"), 3, 4, 8, 9.2, 9.3, 10.3, 10.4, 11, 12,
13, 15, and 16 survive termination.

## 14. Changes to this Agreement

Reallysec may update this Agreement. Each version of the Software is delivered
with the Agreement that applies to it, and the version number and effective
date appear at the top. For a paid License, the Agreement in effect when your
Subscription Term starts applies until that term ends, and an updated Agreement
applies from your next renewal. For trials, an updated Agreement applies when you
install, or upgrade to, a version of the Software that includes it.

## 15. Governing Law and Disputes

This Agreement is governed by the laws of the People's Republic of China,
excluding its conflict-of-laws rules. The parties will first try to resolve any
dispute arising out of or relating to this Agreement through good-faith
negotiation. **If negotiation fails, either party may submit the dispute to the
Hefei Arbitration Commission for arbitration under its rules then in effect. The
seat of arbitration is Hefei, Anhui Province, and the language of arbitration
is Chinese. The award is final and binding on both parties.**

## 16. General

- **Entire agreement.** This Agreement, together with your Order, is the entire
  agreement between you and Reallysec regarding the Software and supersedes all
  prior understandings. Your Order prevails over this Agreement only for the
  products, quantities, prices, payment, and Subscription Term it states. **Except
  for updates under Section 14, any other change to this Agreement, including to
  Sections 9 to 11, takes effect only in a document that both parties sign and
  that names the Section it changes. Terms printed on or attached to your purchase
  order do not apply, even if Reallysec does not object to them.** You have not relied on any statement
  about the Software that is not in this Agreement or your Order. This Agreement
  does not supersede the AGPL or any third-party license.
- **Assignment.** You may not assign this Agreement or the License without
  Reallysec's written consent, except to a successor to all or substantially all
  of your business that agrees to this Agreement. Reallysec may assign this
  Agreement to an affiliate or a successor to its business.
- **Export control.** You will comply with the export control and sanctions
  laws that apply to you and to the Software, including the Export Control Law
  of the People's Republic of China, and will not export, re-export, or
  transfer the Software in violation of them.
- **Force majeure.** Neither party is liable for a delay or failure to perform,
  other than a payment obligation, caused by events beyond its reasonable
  control, including natural disasters, government action, changes in law, and
  failures of power, networks, or third-party services.
- **Notices.** Notices to Reallysec go to the contact address in your Order or,
  if none, to info@reallysec.com. Notices to you go to the contact details in
  your Order or License.
- **Severability and waiver.** If any provision is held unenforceable, the
  remaining provisions remain in effect. Failure to enforce a provision is not a
  waiver.
- **Language.** This Agreement is provided in Chinese and English. If the two
  versions conflict, the Chinese version prevails.

Contact: https://reallysec.com

---

# RST AI Fabric 企业版商业许可协议

版本 1.0 · 自首个随附本协议交付的本软件版本起适用
（订阅期在此之前开始的付费许可证，在该订阅期届满前仍适用原约定的条款）

RST AI Fabric 的核心是开源软件，依据 GNU Affero 通用公共许可证第 3 版（仅限该版本，
「AGPL」）授权，发布于 https://github.com/Reallysec/RST-AI-Fabric 。本协议适用于
RST AI Fabric 企业版，不适用于、也不限制您依据 AGPL 使用开源核心（见第二条）。

本《商业许可协议》（「本协议」）由安徽斯普朗克信息技术有限公司（Anhui
Reallysec Information Technology Ltd.，「版权人」）与安装或使用本软件的个人
或单位（「您」）订立。您激活许可证，或使用许可证安装、使用本软件，即表示同意本
协议。如不同意，请勿激活许可证。您代表单位接受本协议的，即表示您有权代表该单位
签约，「您」指该单位。

您仅将 RST AI Fabric 作为社区版使用的，您对开源核心的使用适用 AGPL；对官方镜像中
同时包含的企业模块，仅适用第二条「未使用许可证时的企业模块」一款。

**请您特别注意本协议中以加粗方式标示的条款。这些条款限制版权人的担保与赔偿
责任，限制您使用本软件的方式，并规定您应承担的责任，包括您用本软件为自己的客户提供
服务时的责任。**

## 一、定义

- **「本软件」**：版权人交付的 RST AI Fabric 企业版，包括容器镜像、企业模块、
  GPU 节点 agent、升级助手、部署文件、文档及版权人提供的任何更新。
- **「开源核心」**：版权人依据 AGPL 发布的 RST AI Fabric 源代码，以及由其构建的
  目标代码。
- **「企业模块」**：版权人仅依据本协议、而不依据 AGPL 授权的软件模块，无论以源代码
  还是目标代码形式提供，不包括第三方组件。
- **「文档」**：版权人为本软件发布或随本软件交付的使用与安装指南。
- **「许可证」**：版权人签发的许可密钥或许可文件，其中载明您的版本类型、功能集、
  推理节点数及期限。
- **「版本类型」**：企业版或试用，以许可证载明为准。社区版是未使用许可证的开源
  核心，依据 AGPL 授权，不适用本协议。
- **「企业功能」**：仅在取得许可证后方可使用的功能，包括由企业模块提供的功能。
- **「推理节点」**：本软件中已启用模型的已启用上游的每个不同网络地址（主机与端口）。
  本软件在 License 页显示该数量，超出时不阻止使用。仅作为社区版运行的安装不计入。
- **「宽限期」**：自本软件最近一次与版权人的许可服务成功通信之日起三（3）日；许可证
  载明更短期限的，以该期限为准。
- **「订阅期」**：付费许可证在许可证或订单中载明的期限。
- **「订单」**：您据以取得许可证的报价单、采购订单或其他文件。
- **「您的数据」**：本软件代您处理的请求、模型回复、文件、凭据、日志、用量记录及
  其他数据。
- **「您的客户」**：您通过本软件向其提供模型或算力访问的第三方。

## 二、许可授予

在您遵守本协议并支付相应费用的前提下，版权人授予您一项非独占、不可转让、不可
再许可的许可：在许可证载明的期限内，为您的内部业务运营安装和使用本软件，推理
节点数不超过许可证或订单允许的数量，功能以您的版本类型为限。您的员工及外包人员可代表您
使用本软件，您对其遵守本协议的情况负责。

您可以在自有硬件上运行本软件，也可以在由您控制、由云服务商或托管服务商代您运营
的基础设施上运行本软件，但该服务商不得为其自身目的使用本软件。

「内部业务运营」包括通过您自己安装的本软件，向您的客户提供由您运营或由您采购的模型和
算力的访问，包括为其开设账号、项目、API Key 及预付余额。**您对向您的客户提供的服务、您与其订立的
协议以及其对本软件的使用独自承担责任。因该等服务引起的、由您的客户向版权人提出
的索赔，由您负责赔偿版权人，但索赔系因版权人违反本协议所致的部分除外。**

试用许可证授予同等权利，但仅限于评估用途，期限以许可证载明的试用期为准。

**开源核心。** 本软件所含的开源核心仍依据 AGPL 向您提供，本协议不限制您依据
AGPL 对其享有的任何权利。在您持有付费许可证期间，您也可以选择将开源核心作为本
软件的一部分、在本条范围内依据本协议使用，此种使用不适用 AGPL 规定的义务。此种
使用包括为您自己的内部业务运营修改开源核心。您不得修改企业模块，版权人无义务
提供其源代码。

**未使用许可证时的企业模块。** 无论您是否持有许可证，官方镜像均包含企业模块。未
使用许可证时，企业功能保持锁定，您仅可依据 AGPL 使用开源核心；此时您可以在不修改
企业模块、企业功能保持锁定的状态下，仅作为官方镜像的一部分复制、存储和运行企业
模块。对该等模块仅适用本款、第三条第 1、2、7 项、第四条、第九条第（二）款及
第（三）款、第十一条、第十五条及第十六条；本协议的任何内容均不适用于您对开源核心的使用。

## 三、限制

**除 AGPL 就开源核心允许的情形外，您不得、亦不得允许任何第三方：**

1. **绕过、禁用、篡改或干扰许可证校验、许可密钥或使企业功能保持锁定的机制，或使用
   您的许可证未涵盖的任何企业功能；**
2. **对企业模块进行解密、反编译、反汇编或反向工程，但适用法律明确允许且不受
   本限制约束的除外；**
3. **除第二条就模型和算力访问允许的情形外，以托管、代管或软件即服务的
   形式向第三方提供本软件或其相当一部分功能；**
4. **出售、出租、租赁、出借、再许可、分发或以其他方式转让本软件或许可证，但经
   版权人书面同意的除外；**
5. **在超出许可证允许范围的推理节点、主机或组织之间共用同一许可证；**
6. **删除、更改或隐藏本软件中的任何版权、商标或许可声明，但您可以使用您的版本类型所含
   的品牌设置功能替换产品名称、标识和配色；**
7. **利用企业模块、从企业模块中获取的信息或版权人提供的非公开技术资料，开发或协助
   他人开发与本软件构成竞争的产品或服务；**
8. **违反适用法律（包括出口管制及数据保护法律）使用本软件。**

您可以对本软件进行基准测试和性能测试。公开测试结果的，须同时公开本软件版本号、
配置及测试方法，以便他人复现。

## 四、权利归属

本软件系许可使用，而非出售。版权人及其许可方保留对本软件的一切权利、所有权及
权益，包括全部知识产权。本协议未明确授予的一切权利均予保留。本协议不授予使用
版权人商标的任何权利。

您就本软件提出的建议或反馈，版权人可不受限制地使用，且不对您负有任何义务。

## 五、第三方组件

本软件包含第三方及开源组件，清单见随本软件交付的 THIRD-PARTY-NOTICES 文件。
各组件依据其各自的条款授权，您对该组件的使用受该条款约束。本协议不限制您在
该等许可项下享有的权利。

## 六、数据

本软件运行于您的环境中。您的数据处于您的控制之下并由您负责，包括在适用的数据
保护法律项下的责任。

- **许可服务。** 为激活和校验许可证，本软件向版权人的许可服务发送许可证标识、产品
  标识及版本号、由机器标识生成的主机指纹哈希值，并在激活时发送许可密钥。本软件不发送您的数据。
  未使用许可证时，本软件不联系许可服务。离线激活不发送任何数据。
- **更新检查。** 除非您关闭更新检查，本软件每天从版权人的更新站下载一次签名的发版文件和
  签名的模型目录，并在您发起在线升级时下载发布文件。这些是普通的下载请求：更新站可见发起
  请求的 IP 地址和本软件版本号，不会收到许可证信息或您的数据。
- **您配置的模型及其他服务。** 本软件将请求（可能包含您的数据）转发至您配置的模型端点、
  内容审核服务、MCP 服务、通知渠道及日志接收端。该等服务由您或您选择的服务商依据其自身条款
  提供，版权人不接收该等数据。
  **大模型生成的内容可能不完整或不正确，相同输入也可能得到不同输出。对于该等
  内容，您须在据以采取行动前由具备相应能力的人员审核。您对与大模型服务商之间的协议、
  您向他人提供的模型负责，并负责遵守适用于该等模型及向其发送数据的法律，包括生成式人工
  智能服务、个人信息保护及数据出境的相关规定。**
- **支持访问。** 您为获取支持而允许版权人访问您的环境或您的数据的，版权人仅为
  提供您所请求的支持而使用该访问权限，依第十二条对您的数据保密，并且在支持完成后
  不保留副本，但经您同意的除外。您自行决定版权人可访问的范围，并应事先移除或遮蔽
  支持所不需要的个人信息及其他敏感数据。

## 七、许可证校验、更新、支持与预览功能

**付费许可证或试用许可证在激活时接受校验；在线激活的，此后还会定期校验。校验失败
且未在宽限期内解决，或许可证到期、被暂停、被吊销的，企业功能停止工作，本软件在不含企业功能
的情况下继续运行。您的数据不会被删除。使用企业功能产生的设置和记录保留在您的
数据库中，但在重新应用有效许可证之前，该等功能不能再使用。具体而言，没有有效许可证期间：
预付费项目余额用完后不再拒绝调用；主用网关发生故障时备用网关不会自动接管；已启用的高级内容
安全规则继续生效，但只能停用。**

版权人可在许可证期限内提供更新。开源核心的更新依据 AGPL 发布。支持、服务水平及
维护仅依据您的订单或单独的支持协议提供。对于非最新版本，以及经您或他人修改的版本，
版权人无义务提供支持或维护。

版权人的许可服务不可用时，版权人可签发替代许可证或离线许可证，以便您继续使用企业
功能。**因超出版权人合理控制的事件，或因您的网络或环境原因导致许可服务中断的，版权人
不承担责任。**

本软件或文档标示为预览、测试或实验性质的功能仅供评估。版权人可随时变更或移除
该等功能，第九条第（一）款不适用于该等功能。

## 八、用量核验

经版权人书面要求（每十二（12）个月不超过一次），您应在三十（30）日内提供经您
授权代表签署的书面说明，载明推理节点数及所用版本类型。仅作为
社区版使用的安装不计入。版权人亦可依据其许可服务保存的激活记录进行核验。**核验
显示使用超出许可证范围的，您应按版权人届时有效的价目表支付超出部分的费用；超出
部分超过百分之五（5%）的，您还应承担版权人为核验支出的合理费用。**

## 九、担保

### （一）有限担保

对于付费许可证，版权人担保：自您首次激活付费许可证之日起九十（90）日内（「担保期」），
本软件的运行与文档描述基本相符。**续订、升级或增购许可证不重新起算担保期。** 如不相符，且您在担保
期内提供了足以复现问题的信息并通知版权人，版权人将尽商业上合理的努力修正本软件。
版权人未能在合理期限内修正的，任何一方均可终止受影响的许可证，版权人将退还订阅期
剩余部分的预付费用。**上述措施是您就违反本担保可获得的唯一救济。您应在发现问题后
三十（30）日内通知版权人，且最迟不得晚于担保期届满。** 本担保不适用于试用许可证、
预览功能、第三方组件、在最新版本中不再出现的问题，以及因修改、误用、您的配置、非由版权人提供的系统或服务，或在
文档未支持的环境中运行而导致的问题。

### （二）免责声明

**除本条第（一）款外，在法律允许的最大范围内，本软件按「现状」及「现有可用」
提供，不附带任何明示或默示的担保，包括对适销性、特定用途适用性及不侵权的担保。
版权人不保证本软件无错误、不中断，亦不保证其能够识别或拦截全部个人信息、违规内容或提示词注入。
由大模型生成的内容可能不准确，您在依赖前须自行审核。本软件是您自身安全控制、
监测及专业判断的辅助工具，不能替代之。**

### （三）您的责任

**下列事项由您负责，因此造成的损失版权人不承担责任：**

1. **备份您的数据，并在生产环境中依赖备份、更新及迁移之前进行测试；**
2. **本软件的配置，包括账号、权限、凭据、网络暴露、价格、额度、内容安全规则及通知渠道；**
3. **通过本软件对您的系统执行的操作（例如启动、停止、伸缩模型服务或删除模型文件），无论由
   人员还是规则发起，以及允许执行该等操作的决定；**
4. **模型服务商收取的费用、您向您的客户收取的款项，以及因您的配置或因非由版权人提供的
   系统或服务，导致用量、费用、余额数据或告警遗漏、延迟或错误；**
5. **由您或为您对本软件进行的修改。**

**本软件供商业用途使用，并非为一旦失效即可能直接导致死亡、人身伤害或严重物质、环境
损害的用途而设计，您不得将其用于该等用途。**

**因您的数据、您对本软件的修改，或您违反本协议或法律使用本软件而引起的第三方索赔，由
您负责赔偿版权人，但索赔系因版权人违反本协议所致的部分除外。**

## 十、知识产权侵权补偿

（一）如第三方主张版权人交付的、依本协议使用的本软件侵犯其著作权、在中国大陆获得
授权的专利权或在中国大陆注册的商标权，或侵犯其商业秘密，版权人将为您就该主张进行抗辩，并支付最终判定由您承担
的赔偿及费用，或经版权人同意的和解金额。本款仅适用于付费许可证，且以您满足下列
条件为前提：（1）及时书面通知版权人；（2）由版权人独自控制抗辩及和解；（3）在
版权人承担费用的前提下提供合理协助。

（二）本软件已成为或经版权人合理判断可能成为前述主张的对象的，版权人可为您取得
继续使用的权利，或修改、替换本软件使其不再侵权且功能基本相当；以上均不具备商业
合理性的，版权人可终止受影响的许可证，并退还订阅期剩余部分的预付费用。

（三）**因下列情形引起的主张，版权人不承担本条项下的义务：第三方及开源组件
（第五条）；开源核心中由版权人以外的人贡献的代码；您的数据；大模型生成的内容；版权人以外的任何人对本软件的修改；本软件与非版权人
提供的产品、数据或流程结合使用，且不结合使用即不会产生该主张；使用本软件的非最新
版本，而使用最新版本即可避免该主张；版权人因该主张要求您停止使用后的继续使用；试用
许可证；违反本协议的使用。您迟延通知的，版权人对因迟延而扩大的损失不承担责任。**

（四）**本条规定了版权人就第三方知识产权主张承担的全部责任，也是您就此可获得的
唯一救济。版权人在本条项下的义务受第十一条约束。**

## 十一、责任限制

**在法律允许的最大范围内，对于任何间接的、附带的、特殊的、后果性的或惩罚性的
损害，或任何利润、收入、数据或业务损失，版权人均不承担责任，即使已被告知该等
损害的可能性。**

**版权人因本协议引起或与之相关的全部累计赔偿责任（无论基于何种法律理论），不
超过首个引起索赔的事件发生前十二（12）个月内您就本软件实际向版权人支付的费用总额。
试用许可证的该金额为人民币一千元（RMB 1,000）；未使用许可证而使用企业模块的，该金额
为人民币一百元（RMB 100）。**

**上述限额是全部索赔合计的总额，而非每项索赔的限额，并包括版权人在第六条、第九条
第（一）款、第十条及第十二条项下的义务、为您抗辩的费用以及向您退还的任何款项。本条的
免责和限额同样适用于版权人的关联方、员工、承包商及供应商。您应采取合理措施减轻损失，
对采取该等措施本可避免的损失，版权人不承担责任。**

本协议的任何条款均不排除版权人造成人身损害的责任、因故意或者重大过失造成财产损失的责任，
以及其他依法不得排除的责任。

## 十二、保密

任何一方对另一方因本协议披露的、标明为保密或按常理应理解为保密的非公开信息负有
保密义务。接收方仅为履行本协议或行使本协议项下的权利而使用该等信息，并至少以合理
的注意程度加以保护。版权人在提供支持过程中接触到的您的数据、您的许可证、企业模块
及其密钥以及非公开价格，均属保密信息。下列信息不适用本条：非因接收方过错已经或
成为公开的信息；接收方事先已知悉的信息；接收方独立开发的信息；依法必须披露的
信息，此种情形下接收方应在法律允许的范围内通知另一方。上述义务在本协议终止满三（3）年
时终止，但对您的数据，在版权人持有期间持续有效；对商业秘密（包括企业模块及其密钥），
在其仍属商业秘密期间持续有效。

## 十三、期限与终止

本协议自您按上文所述方式接受之时生效，持续至本协议终止。付费许可证或试用许可证
到期后，企业功能依第七条停止工作，您可以继续依据 AGPL 使用开源核心。**如您违反
第三条或未支付相应费用，且在收到通知后三十（30）日内未予纠正，版权人可终止
本协议。您违反第三条第 1、2、4 或 7 项的，版权人可书面通知您立即终止本协议。付款经通知
后逾期超过十五（15）日的，或违反第三条的行为持续期间，版权人可暂停您的许可证。**

**除第九条第（一）款、第十条第（二）款规定退款或法律要求退款的情形外，已付费用不予
退还，包括因您违约而终止的情形。您违反第三条或未支付费用的，还应承担版权人为维护权利
支出的合理费用，包括律师费、调查费、公证费和仲裁费。**

**本协议终止后，您须停止使用企业功能并销毁企业模块的全部副本，但您依第二条「未使用
许可证时的企业模块」一款保留的官方镜像中所含的副本除外；版权人可吊销您的
许可证。** 本协议终止不影响您依据 AGPL 对开源核心享有的权利。终止后三十（30）日内，
您可以仅为导出您的数据而继续运行本软件。第二条（关于您的客户所提索赔的赔偿，以及
「未使用许可证时的企业模块」一款）、第三条、第四条、第八条、第九条第（二）款及
第（三）款、第十条第（三）款及第（四）款、第十一条、第十二条、第十三条、第十五条及第十六条在本协议终止后继续
有效。

## 十四、协议变更

版权人可更新本协议。本软件的每个版本均随附适用于该版本的协议，版本号及生效日期
载于协议开头。对于付费许可证，订阅期开始时有效的协议适用至该订阅期届满，更新后的
协议自您下次续订时起适用。对于试用，更新后的协议自您安装或升级至包含
该协议的本软件版本时起适用。

## 十五、适用法律与争议解决

本协议适用中华人民共和国法律（不含法律冲突规则）。因本协议引起的或与本协议
有关的任何争议，双方应首先通过友好协商解决。**协商不成的，任何一方均有权将争议
提交至合肥仲裁委员会，按照其届时有效的仲裁规则进行仲裁。仲裁地点为安徽省合肥
市，仲裁语言为中文。仲裁裁决为终局裁决，对双方均有约束力。**

## 十六、其他

- **完整协议。** 本协议与您的订单共同构成您与版权人之间就本软件达成的完整
  协议，并取代此前的一切约定。订单仅就其载明的产品、数量、价格、付款及订阅期优先于
  本协议。**除第十四条规定的更新外，对本协议的任何其他变更（包括对第九条至第十一条的变更），须以双方签署且
  指明所变更条款的文件作出方为有效。您的采购订单上印制或所附的条款不适用，即使版权人
  未提出异议。** 您确认未依赖本协议及订单以外的任何有关本软件的陈述。
  本协议不取代 AGPL 或任何第三方许可。
- **转让。** 未经版权人书面同意，您不得转让本协议或许可证，但转让给承继您全部
  或实质全部业务并同意本协议的承继方的除外。版权人可将本协议转让给其关联方或
  业务承继方。
- **出口管制。** 您应遵守适用于您及本软件的出口管制与制裁法律，包括《中华人民
  共和国出口管制法》，不得违反该等法律出口、再出口或转让本软件。
- **不可抗力。** 任何一方因超出其合理控制的事件（包括自然灾害、政府行为、法律变更，以及
  电力、网络或第三方服务故障）导致迟延履行或不能履行的（付款
  义务除外），不承担责任。
- **通知。** 致版权人的通知发送至您订单载明的联系地址；订单未载明的，发送至
  info@reallysec.com。致您的通知发送至您订单或许可证载明的联系方式。
- **可分割与弃权。** 任何条款被认定为不可执行的，不影响其余条款的效力。任何一
  方未行使某项条款，不构成对该条款的放弃。
- **语言。** 本协议以中英文两种文本提供，两种文本如有冲突，以中文文本为准。

联系方式：https://reallysec.com
