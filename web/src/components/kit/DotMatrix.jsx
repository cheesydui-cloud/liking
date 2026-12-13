// DotMatrix（蓝图组件）：节点点阵，亮格 = 可用节点。v0.4.6 用户卡 NodeDots 等价抽取。
export function DotMatrix({ count }) {
  const shown = Math.min(count, 8)
  return (
    <span className="uc-dots" aria-hidden="true">
      {Array.from({ length: shown }, (_, i) => <i key={i} />)}
    </span>
  )
}
export { DotMatrix as NodeDots }
