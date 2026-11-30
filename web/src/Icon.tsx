import {
  Activity, ArrowRight, Bookmark, File, ArrowUp, Blocks, Check, ChevronDown, ChevronLeft, ChevronRight,
  CircleHelp, Copy, Cpu, DollarSign, Eye, FileText, Folder, FolderPen, GitBranch, ImagePlus, ListChecks, Paperclip, LoaderCircle, Moon, PanelLeft, Plug,
  PanelRight, Plus, RefreshCw, Search, Settings, ShieldCheck, Sigma, Sparkles, Square,
  SquarePen, Sun, Target, Terminal, TriangleAlert, Wrench, X, Zap,
} from 'lucide-react';

const icons = {
  file: File,
  bookmark: Bookmark,
  attach: Paperclip,
  image: ImagePlus,
  plan: ListChecks,
  provider: Cpu,
  skill: FileText,
  plug: Plug,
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
  folder: Folder,
  'folder-edit': FolderPen,
  bolt: Zap,
  refresh: RefreshCw,
  loading: LoaderCircle,
  terminal: Terminal,
  goal: Target,
  tokens: Sigma,
  cost: DollarSign,
};

export type IconName = keyof typeof icons;

export function Icon({ name, size = 14, label }: { name: IconName; size?: number; label?: string }) {
  const Glyph = icons[name];
  const loading = name === 'loading';
  return <Glyph className={loading ? 'icon spinner' : 'icon'} size={size} strokeWidth={1.75}
    aria-hidden={label ? undefined : true} role={label ? 'img' : undefined} aria-label={label} focusable="false" />;
}
