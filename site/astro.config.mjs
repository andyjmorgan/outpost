import { defineConfig } from 'astro/config';

export default defineConfig({
  site: 'https://agentoutpost.app',
  markdown: {
    shikiConfig: {
      themes: { light: 'github-light', dark: 'github-dark' },
      defaultColor: false,
    },
  },
});
