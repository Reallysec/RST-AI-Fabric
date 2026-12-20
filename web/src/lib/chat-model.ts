// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

const LAST_CHAT_MODEL = "rst-chat-model"

// The gateway does not know what a model does, so names decide. A wrong guess
// only changes which model is preselected.
const NOT_CHAT = /embed|rerank|(^|[-_/])(bge|gte|e5|m3e|whisper|tts|asr|clip|flux|sdxl|stable-diffusion|cosyvoice|sensevoice)([-_./]|\d|$)/i

export function isChatModel(name: string) {
  return !NOT_CHAT.test(name)
}

/** The model to preselect for a chat: the last one used, else the first that can chat. */
export function defaultChatModel(names: string[]): string | undefined {
  const last = localStorage.getItem(LAST_CHAT_MODEL)
  if (last && names.includes(last)) return last
  return names.find(isChatModel) ?? names[0]
}

export function rememberChatModel(name: string) {
  localStorage.setItem(LAST_CHAT_MODEL, name)
}
