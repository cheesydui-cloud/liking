// 极狐漫客组件库（蓝图第 3 章，阶段一 v0.5.0）。
// 页面只拼装本目录组件；CommandPalette 属阶段二（v0.6.0 已落地），TodoList 仍不在此列。
// v0.11.0 #10: the nine 1–3-line re-export shim files that used to sit
// between this index and the real implementations are gone — the index
// now points straight at the real modules (ui / cardBits / Flag /
// RelayDiagram / Layout), so the kit is an index, not a maze.
export { Card, StatCard } from './Card'
export { ServerDataPanel } from './DataPanel'
export { UserDataPanel } from './UserDataPanel'
export { DotMatrix, NodeDots } from './DotMatrix'
export { AlertBand } from './AlertBand'
export { Countdown } from './Countdown'
export { CommandPalette } from './CommandPalette'
export { Badge as Capsule, Empty as EmptyState, Meter, Drawer, DrawerSection, Modal } from '../ui'
export { Ring, ringTone, Bars7 as SparkBars } from '../../lib/cardBits'
export { default as Flag, REGIONS, regionName, regionOf } from '../Flag'
export { RelayDiagram as ChainTrack } from '../RelayDiagram'
export { NodeCard } from '../LineCard'
export { Layout as AppShell } from '../Layout'
