// 网页打开时会补收没看过的通知，它们其实是以前发生的。
// 正在处理这样的通知时，返回它发生的时间（毫秒）；平时、桌面版都返回 null。
export function replayedAt(): number | null {
  return (window as { muxReplayedAt?: number }).muxReplayedAt ?? null
}
