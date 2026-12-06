import {
  Activity, Archive, ArchiveRestore, ArrowRight, BarChart3, Bookmark, File, ArrowUp, Blocks, Check, ChevronDown, ChevronLeft, ChevronRight,
  CircleHelp, Command, Ellipsis, Copy, Cpu, DollarSign, Eye, FileText, Flame, Folder, FolderPen, GitBranch, Globe, ImagePlus, ListChecks, ListPlus, Paperclip, LoaderCircle, Moon, PanelLeft, Plug,
  PanelRight, Plus, RefreshCw, RotateCcw, Search, Settings, ShieldCheck, Sigma, Sparkles, Square,
  SquarePen, Sun, Target, Terminal, ThumbsDown, ThumbsUp, Trash2, TriangleAlert, Undo2, Wrench, X, Zap,
} from 'lucide-react';

const icons = {
  file: File,
  chart: BarChart3,
  flame: Flame,
  archive: Archive,
  'archive-restore': ArchiveRestore,
  trash: Trash2,
  bookmark: Bookmark,
  attach: Paperclip,
  image: ImagePlus,
  plan: ListChecks,
  queue: ListPlus,
  provider: Cpu,
  skill: FileText,
  plug: Plug,
  extensions: Blocks,
  search: Search,
  plus: Plus,
  down: ChevronDown,
  settings: Settings,
  more: Ellipsis,
  compose: SquarePen,
  sidebar: PanelLeft,
  panel: PanelRight,
  up: ArrowUp,
  stop: Square,
  check: Check,
  close: X,
  copy: Copy,
  command: Command,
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
  globe: Globe,
  alert: TriangleAlert,
  question: CircleHelp,
  eye: Eye,
  folder: Folder,
  'folder-edit': FolderPen,
  bolt: Zap,
  refresh: RefreshCw,
  retry: RotateCcw,
  undo: Undo2,
  loading: LoaderCircle,
  terminal: Terminal,
  goal: Target,
  'thumb-up': ThumbsUp,
  'thumb-down': ThumbsDown,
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
