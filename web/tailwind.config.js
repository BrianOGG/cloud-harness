/** @type {import('tailwindcss').Config} */
export default {
  content: ['./index.html', './src/**/*.{ts,tsx}'],
  darkMode: ['selector', '[data-theme="dark"]'],
  corePlugins: { preflight: false },
  theme: {
    fontSize: {
      '2xs': ['var(--fs-2xs)', { lineHeight: '1rem' }],
      xs: ['var(--fs-xs)', { lineHeight: '1rem' }],
      sm: ['var(--fs-sm)', { lineHeight: '1.25rem' }],
      base: ['var(--fs-base)', { lineHeight: '1.5rem' }],
      xl: ['var(--fs-xl)', { lineHeight: '1.75rem' }],
    },
    borderRadius: {
      none: '0',
      sm: 'var(--radius-sm)',
      md: 'var(--radius-md)',
      lg: 'var(--radius-lg)',
      full: 'var(--radius-pill)',
    },
    extend: {
      fontFamily: {
        sans: ['var(--font)'],
        mono: ['var(--mono)'],
      },
      colors: {
        background: 'var(--frame)',
        sheet: 'var(--sheet)',
        card: 'var(--sheet)',
        surface: 'var(--surface)',
        'surface-2': 'var(--surface-2)',
        popover: 'var(--bg-pop)',
        muted: 'var(--surface)',
        foreground: 'var(--ink)',
        'secondary-foreground': 'var(--ink-2)',
        'muted-foreground': 'var(--ink-3)',
        'subtle-foreground': 'var(--ink-4)',
        primary: {
          DEFAULT: 'var(--inv)',
          foreground: 'var(--inv-ink)',
        },
        secondary: {
          DEFAULT: 'var(--surface)',
          foreground: 'var(--ink)',
        },
        destructive: {
          DEFAULT: 'var(--red)',
          foreground: '#FFFFFF',
          soft: 'var(--red-soft)',
        },
        success: {
          DEFAULT: 'var(--ok)',
          soft: 'var(--ok-soft)',
        },
        warning: {
          DEFAULT: 'var(--warn)',
          soft: 'var(--warn-soft)',
        },
        info: {
          DEFAULT: 'var(--blue)',
          soft: 'var(--blue-soft)',
        },
        border: 'var(--line)',
        'border-strong': 'var(--line-2)',
        ring: 'var(--blue)',
        hover: 'var(--hover)',
        active: 'var(--active)',
      },
      boxShadow: {
        sheet: 'var(--sh-sheet)',
        island: 'var(--sh-island)',
        composer: 'var(--sh-comp)',
        popover: 'var(--sh-pop)',
      },
    },
  },
};
