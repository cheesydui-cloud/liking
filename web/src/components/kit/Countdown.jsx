// Countdown（蓝图组件）：到期倒计时（大数字 + 日期小字 + 分级胶囊）。
// 标记与 v0.4.6 Users 页 .uc-cd / .uc-cdpill 一致。
export function Countdown({ big, small, tone, pillText }) {
  return (
    <>
      <span className="uc-cd"><b>{big}</b><small>{small}</small></span>
      {pillText ? <span className={`uc-cdpill is-${tone}`}>{pillText}</span> : null}
    </>
  )
}
