// The left menu (fork: regrouped 2026-12-09 by what you are doing). Overview stands alone on top;
// then the engagement chosen in the header (its results, then the evidence behind them), how an
// engagement is set up, the agents and models that run it, the browser chat (its own pages, closed
// by default) and the system pages. The command palette uses the same list.
import {
  BarChart3,
  Bot,
  ClipboardList,
  Clock,
  Cpu,
  FileText,
  FolderOpen,
  GitBranch,
  Globe,
  KeyRound,
  Code2,
  Layers,
  LayoutDashboard,
  LayoutGrid,
  MessageSquare,
  Plug,
  Radio,
  ScrollText,
  Server,
  Settings as SettingsIcon,
  Shield,
  Target,
  Terminal,
  Wrench,
} from 'lucide-react'
import type { LucideIcon } from 'lucide-react'

export interface NavItem {
  to: string
  icon: LucideIcon
  label: string
  badgeKey?: 'findings' | 'assets'
  /** Shown on hover: what the page is for. */
  hint?: string
  /** About one engagement: hidden until one is chosen in the top bar. */
  scoped?: boolean
}

export interface NavGroup {
  label: string
  items: NavItem[]
  /** No section header (the top entry). */
  bare?: boolean
  /** Closed until opened once (the choice is remembered). */
  defaultClosed?: boolean
  /** The header shows the engagement chosen in the top bar. */
  engagement?: boolean
}

export const navGroups: NavGroup[] = [
  {
    label: 'Home',
    bare: true,
    items: [{ to: '/overview', icon: LayoutGrid, label: 'Overview', hint: 'Every engagement: runs, findings, PoCs, traffic, activity' }],
  },
  {
    label: 'Engagement',
    engagement: true,
    items: [
      { scoped: true, to: '/', icon: LayoutDashboard, label: 'Dashboard', hint: 'The chosen engagement at a glance' },
      { scoped: true, to: '/findings', icon: Shield, label: 'Findings', badgeKey: 'findings', hint: 'Findings, their PoCs, retests and thread' },
      { scoped: true, to: '/coverage', icon: Target, label: 'Coverage', hint: 'What was tested, what is still open and why' },
      { scoped: true, to: '/report', icon: FileText, label: 'Report' },
    ],
  },
  {
    label: 'Evidence',
    items: [
      { scoped: true, to: '/assets', icon: Server, label: 'Assets', badgeKey: 'assets', hint: 'Hosts, services and technologies found' },
      { scoped: true, to: '/traffic', icon: Globe, label: 'Traffic', hint: 'Every recorded request; copy as curl' },
      { scoped: true, to: '/graph', icon: GitBranch, label: 'Graph', hint: 'Goals, intents, facts and findings as a graph' },
      { scoped: true, to: '/activity', icon: Clock, label: 'Activity', hint: 'What the agents did, in order' },
    ],
  },
  {
    label: 'Setup',
    items: [
      { to: '/engagements', icon: Layers, label: 'Engagements', hint: 'Create, choose and manage engagements' },
      { scoped: true, to: '/tasks', icon: ClipboardList, label: 'Goals & hints', hint: 'The engagement’s goals and the hints given to agents' },
      { scoped: true, to: '/credentials', icon: KeyRound, label: 'Credentials', hint: 'Test accounts and tokens the agents may use' },
      { scoped: true, to: '/source', icon: Code2, label: 'Source code', hint: 'The client’s code for white-box testing (read-only at /src in runs)' },
    ],
  },
  {
    label: 'Agents',
    items: [
      { to: '/models', icon: Cpu, label: 'Models', hint: 'Sign-ins and API keys the runs use' },
      { to: '/tools', icon: Wrench, label: 'Tools', hint: 'The artex tool catalog and skill files' },
      { to: '/usage', icon: BarChart3, label: 'Usage', hint: 'Plan limits and token use' },
    ],
  },
  {
    label: 'Web chat',
    defaultClosed: true,
    items: [
      { to: '/chat', icon: MessageSquare, label: 'Chat', hint: 'Chat with an agent in the browser' },
      { to: '/agents', icon: Bot, label: 'Chat presets', hint: 'Presets for chat conversations' },
      { to: '/mcp-servers', icon: Plug, label: 'MCP servers', hint: 'Servers available to chat conversations' },
      { to: '/intercept', icon: Radio, label: 'Intercept', hint: 'Which tool calls chat conversations may make' },
      { to: '/commands', icon: Terminal, label: 'Chat commands', hint: 'Tool calls made in chat conversations' },
      { to: '/workspace', icon: FolderOpen, label: 'Chat workspace', hint: 'Files in the chat’s workspace' },
    ],
  },
  {
    label: 'System',
    items: [
      { to: '/logs', icon: ScrollText, label: 'Logs' },
      { to: '/settings', icon: SettingsIcon, label: 'Settings' },
    ],
  },
]
