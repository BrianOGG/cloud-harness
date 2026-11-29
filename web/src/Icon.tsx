import {
  Activity, ArrowRight, ArrowUp, Blocks, Check, ChevronDown, ChevronLeft, ChevronRight,
  CircleHelp, Copy, DollarSign, Eye, FolderPen, GitBranch, LoaderCircle, Moon, PanelLeft,
  PanelRight, Plus, RefreshCw, Search, Settings, ShieldCheck, Sigma, Sparkles, Square,
  SquarePen, Sun, Terminal, TriangleAlert, Wrench, X, Zap,
} from 'lucide-react';

const icons = {
  extensions: Blocks,
  search: Search,
  plus: Plus,
  down: ChevronDown,
  settings: Settings,
  compose: SquarePen,
  sidebar: PanelLeft,
  panel: PanelRight,
  up: ArrowUp,
  stop: Square,
  check: Check,
  close: X,
  copy: Copy,
  right: ChevronRight,
  left: ChevronLeft,
  'arrow-right': ArrowRight,
  sun: Sun,
  moon: Moon,
  shield: ShieldCheck,
  activity: Activity,
  tool: Wrench,
  spark: Sparkles,
  branch: GitBranch,
  alert: TriangleAlert,
  question: CircleHelp,
  eye: Eye,
  'folder-edit': FolderPen,
  bolt: Zap,
  refresh: RefreshCw,
  loading: LoaderCircle,
  terminal: Terminal,
  tokens: Sigma,
  cost: DollarSign,
};

export type IconName = keyof typeof icons;

export function Icon({ name, size = 14, label }: { name: IconName; size?: number; label?: string }) {
  const Glyph = icons[name];
  const loading = name === 'loading';
  return <Glyph className={loading ? 'icon spinner' : 'icon'} size={size} strokeWidth={1.75}
    style={loading ? { border: 0, width: size, height: size } : undefined}
    aria-hidden={label ? undefined : true} role={label ? 'img' : undefined} aria-label={label} focusable="false" />;
}
