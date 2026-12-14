/* SPDX-License-Identifier: BSD-3-Clause */
/* ── User agreement and privacy policy ────────────────────────────
 * This file is the single source of truth for the in-app agreement.
 * Bump LEGAL_VERSION whenever the text changes so every client asks again.
 */
import { esc } from "./utils.js";

export const LEGAL_VERSION = "2026-12-13";
export const LEGAL_TITLE = "Snet 用户使用与隐私协议";
export const LEGAL_OPERATOR = "S.shidi";
export const LEGAL_EMAIL = "s.shidi@gmail.com";
export const LEGAL_WECHAT = "S-shidi";

const LEGAL_STORAGE_KEY = "snet.legal.acceptance";

export type LegalAcceptance = {
  version: string;
  acceptedAt: number;
  platform: string;
};

type LegalSection = { title: string; paragraphs: string[] };

const sections: LegalSection[] = [
  {
    title: "特别提示",
    paragraphs: [
      "本协议适用于 Snet 客户端软件、Web 控制台及相关官方服务。请您在使用前完整阅读本协议，特别是免责声明、责任限制、隐私与数据处理、公网访问相关条款。",
      "您勾选“我已阅读并同意”、安装、复制、运行或以其他方式使用本软件，即表示您已阅读、理解并同意受本协议约束。如您不同意本协议任何内容，请立即停止使用并卸载本软件。",
      "本协议仅以中文版本为准。",
    ],
  },
  {
    title: "一、定义",
    paragraphs: [
      "1.1 “本软件”指 Snet 客户端、Web 控制台、命令行工具及相关组件。",
      "1.2 “官方服务”指由我们提供的默认协调服务器、中继、公网访问入口及相关配套服务。",
      "1.3 “自建服务”指您或第三方自行部署的协调服务器、中继、公网访问入口等服务。",
      "1.4 “网络”指通过本软件创建或加入的虚拟私有网络。",
      "1.5 “公网访问”指通过域名将公网请求转发至网络内目标设备指定端口的反向代理能力。",
    ],
  },
  {
    title: "二、协议接受与变更",
    paragraphs: [
      "2.1 您应具备与使用本软件相适应的民事行为能力。如您为未成年人，应在监护人同意和指导下使用。",
      "2.2 我们可能因功能、法律或安全原因更新本协议。更新后的协议将在软件内展示；如您继续使用，视为接受更新内容。",
      "2.3 如您不同意更新后的协议，应停止使用并卸载本软件。",
    ],
  },
  {
    title: "三、软件与服务说明",
    paragraphs: [
      "3.1 本软件用于建立私有虚拟网络、设备互联、子网路由、中继及公网访问。",
      "3.2 官方服务与自建服务可能由不同主体运营。自建服务的数据处理、可用性、安全性和合规性由部署者负责。",
      "3.3 本软件不提供 0.0.0.0/0 全局出口、流媒体加速、CDN 或任何形式的违法网络访问服务。",
      "3.4 我们可能随时改进、调整或停止部分功能；涉及重大权益变化的，我们将以合理方式提示。",
    ],
  },
  {
    title: "四、设备、账号与安全",
    paragraphs: [
      "4.1 您应妥善保管管理密码、设备密钥、邀请链接、WireGuard 配置及其他凭证。",
      "4.2 您应对通过您的设备、网络或账号实施的行为负责。",
      "4.3 您不得将本软件用于未经授权的设备、网络或系统。",
      "4.4 您应自行采取合理安全措施，包括但不限于访问控制、强密码、最小权限、日志审计和备份。",
    ],
  },
  {
    title: "五、使用规范",
    paragraphs: [
      "您承诺不利用本软件从事以下行为：",
      "5.1 违反适用法律法规或公序良俗；",
      "5.2 未经授权访问、干扰、破坏他人网络、系统或数据；",
      "5.3 传播恶意软件、病毒、木马、勒索软件或其他有害程序；",
      "5.4 实施网络攻击、扫描、爆破、欺诈、垃圾信息或其他滥用行为；",
      "5.5 侵犯他人知识产权、商业秘密、隐私权或其他合法权益；",
      "5.6 规避合法的访问控制、网络安全管理制度或监管要求；",
      "5.7 通过公网访问功能暴露违法、侵权、有害或未经授权的服务；",
      "5.8 其他可能损害我们、其他用户或第三方合法权益的行为。",
    ],
  },
  {
    title: "六、公网访问与第三方服务",
    paragraphs: [
      "6.1 公网访问功能会将公网域名请求转发至您网络内的目标设备和端口。您应确保目标服务安全、合法，并已采取必要的身份认证和访问控制。",
      "6.2 公网访问入口可能终止 TLS 连接，因此入口运营者可能接触 HTTP 请求、响应、源 IP、访问时间等数据。请勿通过公网访问暴露高度敏感信息，除非您已采取端到端加密等额外措施。",
      "6.3 使用公网访问可能涉及域名注册、ICP 备案、公安备案、证书签发、内容安全等法定义务，相关责任由您或相应运营者承担。",
      "6.4 本软件可能使用 GitHub Releases、DNS、证书签发机构、云服务商等第三方服务。第三方服务受其自身条款和隐私政策约束。",
    ],
  },
  {
    title: "七、隐私与数据处理",
    paragraphs: [
      "7.1 本地数据：本软件可能在您的设备本地保存设备 ID、设备名称、网络配置、虚拟 IP、WireGuard 密钥、日志、语言设置、登录令牌及协议同意记录。管理密码以不可逆哈希形式保存在本地配置中。",
      "7.2 协调服务器数据：为提供网络创建、加入、成员管理、在线状态、路由和公网访问功能，协调服务器可能处理网络名称、设备 ID、设备名称、公钥、虚拟 IP、在线状态、子网路由、公网访问配置、时间戳、IP 地址及套餐/用量元数据。",
      "7.3 中继数据：中继主要用于转发加密隧道流量。中继运营者可能看到流量元数据，但通常无法解密 WireGuard 载荷。元数据仍可能反映通信时间、流量大小和网络地址。",
      "7.4 公网访问数据：公网访问入口可能处理域名、HTTP 请求和响应、源 IP、访问时间、错误日志等。入口运营者可能为安全、排障和合规目的记录相关日志。",
      "7.5 更新检查：本软件可能向 GitHub Releases 或更新服务查询版本信息，该过程可能暴露 IP 地址、客户端版本和请求时间。",
      "7.6 Cookie 与本地存储：Web 控制台可能使用 Cookie 或 localStorage 保存登录令牌、语言偏好、协议同意记录和引导状态。我们不使用广告 Cookie，不进行广告画像。",
      "7.7 共享与披露：我们不会出售您的个人信息。除以下情形外，我们不会向第三方披露：（1）获得您的同意；（2）为提供官方服务所必需；（3）遵守法律法规、司法或监管要求；（4）保护我们、用户或第三方的合法权益；（5）企业合并、重组或资产转让中的必要披露。",
      "7.8 保留与删除：我们仅在实现本协议目的所需期间保留数据，法律法规另有规定的除外。您可以删除本地配置、退出网络或卸载本软件；自建服务的数据删除请联系相应部署者。",
      "7.9 安全：我们采取合理的技术和管理措施保护数据，但互联网环境不存在绝对安全。您应自行评估风险并采取额外保护措施。",
    ],
  },
  {
    title: "八、知识产权与开源许可",
    paragraphs: [
      "8.1 本软件客户端部分按 BSD-3-Clause 许可证开源，具体以仓库许可证文件为准。",
      "8.2 本协议不转让本软件的知识产权。您应遵守开源许可证及第三方组件许可证。",
      "8.3 Snet 名称、标识及相关品牌权益归其权利人所有。",
    ],
  },
  {
    title: "九、免责声明",
    paragraphs: [
      "9.1 本软件按“现状”提供。在法律允许的最大范围内，我们不对适销性、特定用途适用性、不侵权、持续可用性作出明示或默示保证。",
      "9.2 网络连通性受设备、操作系统、网络环境、NAT、运营商、第三方服务等因素影响，我们不保证任何特定连接质量、延迟、带宽或可用性。",
      "9.3 您应自行备份重要数据。对于因配置错误、设备故障、网络中断、第三方服务或用户操作导致的数据丢失，我们不承担责任，法律另有强制性规定的除外。",
    ],
  },
  {
    title: "十、责任限制",
    paragraphs: [
      "在法律允许的最大范围内，我们不对间接损失、附带损失、特殊损失、惩罚性损失、利润损失、数据损失或业务中断承担责任。我们的累计责任不超过您在争议发生前十二个月内为官方服务实际支付的费用；如官方服务为免费提供，则以法律允许的最低责任限额为准。",
    ],
  },
  {
    title: "十一、赔偿",
    paragraphs: [
      "因您违反本协议、法律法规或侵犯第三方权益，导致我们或第三方遭受索赔、损失、处罚或费用的，您应予以赔偿，包括合理的律师费。",
    ],
  },
  {
    title: "十二、终止",
    paragraphs: [
      "12.1 您可以随时停止使用并卸载本软件。",
      "12.2 如您违反本协议或法律法规，我们可暂停或终止向您提供官方服务。",
      "12.3 终止后，本协议中关于知识产权、免责声明、责任限制、赔偿和争议解决的条款继续有效。",
    ],
  },
  {
    title: "十三、法律适用与争议解决",
    paragraphs: [
      "本协议适用中华人民共和国法律。因本协议产生的争议，双方应友好协商；协商不成的，提交运营者所在地有管辖权的人民法院解决。若您为消费者，适用法律赋予您的强制性权利不受本协议影响。",
    ],
  },
  {
    title: "十四、联系我们",
    paragraphs: [
      `运营者：${LEGAL_OPERATOR}`,
      `邮箱：${LEGAL_EMAIL}`,
      `微信：${LEGAL_WECHAT}`,
    ],
  },
];

export function legalHTML(): string {
  const head = `<div class="legal-meta">
    <div><b>版本：</b>V1.0（${esc(LEGAL_VERSION)}）</div>
    <div><b>运营者：</b>${esc(LEGAL_OPERATOR)}</div>
    <div><b>邮箱：</b>${esc(LEGAL_EMAIL)}</div>
    <div><b>微信：</b>${esc(LEGAL_WECHAT)}</div>
  </div>`;
  const body = sections.map((section) => `
    <section class="legal-section">
      <h4>${esc(section.title)}</h4>
      ${section.paragraphs.map((p) => `<p>${esc(p)}</p>`).join("")}
    </section>`).join("");
  return `<div class="legal-doc">${head}${body}</div>`;
}

export function readLocalLegalAcceptance(): LegalAcceptance | null {
  try {
    const raw = localStorage.getItem(LEGAL_STORAGE_KEY);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as Partial<LegalAcceptance>;
    if (!parsed.version || typeof parsed.version !== "string") return null;
    return {
      version: parsed.version,
      acceptedAt: Number(parsed.acceptedAt || 0) || Date.now(),
      platform: String(parsed.platform || ""),
    };
  } catch {
    return null;
  }
}

export function writeLocalLegalAcceptance(platform: string): LegalAcceptance {
  const record: LegalAcceptance = {
    version: LEGAL_VERSION,
    acceptedAt: Date.now(),
    platform,
  };
  try { localStorage.setItem(LEGAL_STORAGE_KEY, JSON.stringify(record)); } catch {}
  return record;
}

export function hasCurrentLegalAcceptance(record: LegalAcceptance | null | undefined): boolean {
  return !!record && record.version === LEGAL_VERSION;
}

export function clearLocalLegalAcceptance(): void {
  try { localStorage.removeItem(LEGAL_STORAGE_KEY); } catch {}
}
