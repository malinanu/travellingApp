import type { Config } from 'tailwindcss';

const config: Config = {
  darkMode: 'class',
  content: [
    './app/**/*.{ts,tsx}',
    './components/**/*.{ts,tsx}',
    '../packages/charts/src/**/*.tsx',
    '../packages/shared/src/**/*.tsx',
  ],
  theme: {
    extend: {
      colors: {
        cream: 'var(--cream)',
        sand: 'var(--sand)',
        ink: 'var(--ink)',
        'ink-soft': 'var(--ink-soft)',
        muted: 'var(--muted)',
        line: 'var(--line)',
        accent: 'var(--accent)',
        'accent-tint': 'var(--accent-tint)',
        sun: 'var(--sun)',
        coral: 'var(--coral)',
        danger: 'var(--danger)',
        surface: 'var(--surface)',
      },
      fontFamily: {
        sans: ['var(--font-nunito)', 'ui-rounded', 'system-ui', 'sans-serif'],
        display: ['var(--font-fredoka)', 'ui-rounded', 'system-ui', 'sans-serif'],
      },
      borderRadius: {
        xl2: '18px',
      },
    },
  },
  plugins: [],
};
export default config;
