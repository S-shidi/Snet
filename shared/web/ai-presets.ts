/* SPDX-License-Identifier: BSD-3-Clause */
/* Provider presets for the SSH AI assistant configuration. All endpoints are
 * OpenAI Chat Completions compatible; users can always edit the filled values. */

export type AIProviderPreset = {
  id: string;
  label: string;
  baseUrl: string;
  defaultModel: string;
  modelPlaceholder: string;
  keyPlaceholder: string;
  description: string;
};

export const CUSTOM_AI_PROVIDER_ID = "custom";

export const AI_PROVIDER_PRESETS: AIProviderPreset[] = [
  {
    id: CUSTOM_AI_PROVIDER_ID,
    label: "当前自定义配置",
    baseUrl: "",
    defaultModel: "",
    modelPlaceholder: "deepseek-chat / qwen-turbo / glm-4-flash",
    keyPlaceholder: "按服务商填写，本地模型可留空",
    description: "保留当前已保存或手动填写的 Base URL、模型与 API Key。",
  },
  {
    id: "zhipu-coding",
    label: "智谱 BigModel（Coding Plan）",
    baseUrl: "https://open.bigmodel.cn/api/coding/paas/v4",
    defaultModel: "glm-5.3-flash",
    modelPlaceholder: "glm-5.3-flash（以控制台可用模型为准）",
    keyPlaceholder: "智谱开放平台 API Key",
    description: "OpenAI Chat Completions 协议；适合 Coding Plan 用户，推荐 Flash 系列低成本模型。",
  },
  {
    id: "zhipu",
    label: "智谱 BigModel（通用）",
    baseUrl: "https://open.bigmodel.cn/api/paas/v4",
    defaultModel: "glm-4-flash",
    modelPlaceholder: "glm-4-flash / glm-4.5-flash",
    keyPlaceholder: "智谱开放平台 API Key",
    description: "智谱通用 OpenAI 兼容接口，推荐 GLM Flash 系列低成本模型。",
  },
  {
    id: "deepseek",
    label: "DeepSeek",
    baseUrl: "https://api.deepseek.com/v1",
    defaultModel: "deepseek-chat",
    modelPlaceholder: "deepseek-chat",
    keyPlaceholder: "DeepSeek API Key（sk-...）",
    description: "推荐非推理模型 deepseek-chat：中文好、支持工具调用、成本低。",
  },
  {
    id: "dashscope",
    label: "阿里云百炼 DashScope",
    baseUrl: "https://dashscope.aliyuncs.com/compatible-mode/v1",
    defaultModel: "qwen-turbo",
    modelPlaceholder: "qwen-turbo / qwen-plus",
    keyPlaceholder: "DashScope API Key",
    description: "兼容 OpenAI Chat Completions；qwen-turbo 成本较低，qwen-plus 能力更均衡。",
  },
  {
    id: "ark",
    label: "火山方舟 Ark",
    baseUrl: "https://ark.cn-beijing.volces.com/api/v3",
    defaultModel: "",
    modelPlaceholder: "豆包 Lite / Flash 模型或接入点 ID（ep-...）",
    keyPlaceholder: "火山方舟 API Key",
    description: "模型可填写豆包 Lite/Flash 模型 ID 或推理接入点 ID，以方舟控制台为准。",
  },
  {
    id: "moonshot",
    label: "Moonshot Kimi",
    baseUrl: "https://api.moonshot.cn/v1",
    defaultModel: "",
    modelPlaceholder: "moonshot-v1-8k 或控制台可用模型",
    keyPlaceholder: "Moonshot API Key",
    description: "月之暗面 OpenAI 兼容接口；选择支持工具调用的模型。",
  },
  {
    id: "siliconflow",
    label: "硅基流动 SiliconFlow",
    baseUrl: "https://api.siliconflow.cn/v1",
    defaultModel: "Qwen/Qwen2.5-7B-Instruct",
    modelPlaceholder: "Qwen/Qwen2.5-7B-Instruct 等支持 tools 的模型",
    keyPlaceholder: "SiliconFlow API Key",
    description: "开源模型聚合服务；可选 Qwen 等低成本支持工具调用的模型。",
  },
  {
    id: "hunyuan",
    label: "腾讯混元",
    baseUrl: "https://api.hunyuan.cloud.tencent.com/v1",
    defaultModel: "hunyuan-lite",
    modelPlaceholder: "hunyuan-lite / hunyuan-turbos-latest",
    keyPlaceholder: "腾讯云混元 API Key",
    description: "腾讯混元 OpenAI 兼容接口；低成本和较大模型按需选择并确认支持工具调用。",
  },
  {
    id: "qianfan",
    label: "百度千帆",
    baseUrl: "https://qianfan.baidubce.com/v2",
    defaultModel: "ernie-speed-128k",
    modelPlaceholder: "ernie-speed-128k / 控制台可用模型",
    keyPlaceholder: "百度千帆 API Key",
    description: "百度智能云千帆 OpenAI 兼容 v2 接口；选择支持工具调用的模型。",
  },
  {
    id: "ollama",
    label: "本地 Ollama",
    baseUrl: "http://127.0.0.1:11434/v1",
    defaultModel: "qwen2.5:7b",
    modelPlaceholder: "qwen2.5:7b / qwen3:8b 等支持 tools 的模型",
    keyPlaceholder: "本地模型可留空",
    description: "零 API 调用费；模型需运行在发起端 daemon 所在主机并支持工具调用。",
  },
  {
    id: "lmstudio",
    label: "本地 LM Studio",
    baseUrl: "http://127.0.0.1:1234/v1",
    defaultModel: "",
    modelPlaceholder: "本地已加载且支持 tools 的模型",
    keyPlaceholder: "本地模型可留空",
    description: "零 API 调用费；需在 daemon 所在主机启动 LM Studio 本地服务并开启工具调用。",
  },
];

export function normalizeAIBaseUrl(value: string): string {
  return String(value || "").trim().replace(/\/+$/, "");
}

export function aiProviderPresetById(id: string): AIProviderPreset {
  return AI_PROVIDER_PRESETS.find((p) => p.id === id)
    || AI_PROVIDER_PRESETS[0];
}

export function matchAIProviderPreset(baseUrl: string): AIProviderPreset {
  const norm = normalizeAIBaseUrl(baseUrl);
  if (!norm) return AI_PROVIDER_PRESETS[0];
  return AI_PROVIDER_PRESETS.find((p) => p.id !== CUSTOM_AI_PROVIDER_ID && normalizeAIBaseUrl(p.baseUrl) === norm)
    || AI_PROVIDER_PRESETS[0];
}

export function aiProviderOptionsHTML(selectedId = CUSTOM_AI_PROVIDER_ID): string {
  return AI_PROVIDER_PRESETS.map((p) => (
    `<option value="${p.id}"${p.id === selectedId ? " selected" : ""}>${p.label}</option>`
  )).join("");
}
