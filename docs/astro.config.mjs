import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';

export default defineConfig({
  site: 'https://giovi321.github.io',
  base: '/panopticon',
  integrations: [
    starlight({
      title: 'Panopticon',
      description: 'Self-hosted monitoring core for a homelab: documentation',
      logo: {
        src: './src/assets/logo.svg',
        replacesTitle: false,
      },
      favicon: '/favicon.svg',
      customCss: [
        '@fontsource-variable/atkinson-hyperlegible-next/index.css',
        '@fontsource-variable/atkinson-hyperlegible-mono/index.css',
        './src/styles/theme.css',
      ],
      expressiveCode: {
        styleOverrides: {
          borderRadius: '2px',
          codeFontFamily: "'Atkinson Hyperlegible Mono Variable', ui-monospace, monospace",
          uiFontFamily: "'Atkinson Hyperlegible Next Variable', ui-sans-serif, system-ui, sans-serif",
        },
      },
      social: [
        {
          icon: 'github',
          label: 'GitHub',
          href: 'https://github.com/giovi321/panopticon',
        },
      ],
      editLink: {
        baseUrl: 'https://github.com/giovi321/panopticon/edit/main/docs/',
      },
      sidebar: [
        { label: 'Home', link: '/' },
        {
          label: 'Getting started',
          items: [
            { label: 'What Panopticon is', link: '/getting-started/introduction/' },
            { label: 'Quick start', link: '/getting-started/quick-start/' },
            { label: 'Install with a coding agent', link: '/getting-started/install-with-agent/' },
            { label: 'First sign-in', link: '/getting-started/first-sign-in/' },
          ],
        },
        {
          label: 'User guide',
          items: [
            { label: 'Status', link: '/user-guide/status/' },
            { label: 'Issues', link: '/user-guide/issues/' },
            { label: 'Rules and hysteresis', link: '/user-guide/rules/' },
            { label: 'Folders and filters', link: '/user-guide/folders-and-filters/' },
            { label: 'Map and dependencies', link: '/user-guide/map/' },
            { label: 'Decisions', link: '/user-guide/decisions/' },
            { label: 'Status light', link: '/user-guide/status-light/' },
            { label: 'Containers', link: '/user-guide/containers/' },
            { label: 'Disks', link: '/user-guide/disks/' },
            { label: 'Storage', link: '/user-guide/storage/' },
            { label: 'Issue notes in the vault', link: '/user-guide/issue-notes/' },
          ],
        },
        {
          label: 'Admin guide',
          items: [
            { label: 'Configuration reference', link: '/admin-guide/configuration/' },
            { label: 'Authentication', link: '/admin-guide/authentication/' },
            { label: 'MQTT and server-status', link: '/admin-guide/mqtt/' },
            { label: 'Webhook ingest', link: '/admin-guide/webhook-ingest/' },
            { label: 'Probes', link: '/admin-guide/probes/' },
            { label: 'Channels', link: '/admin-guide/channels/' },
            { label: 'Notification gate', link: '/admin-guide/notification-gate/' },
            { label: 'MCP access', link: '/admin-guide/mcp-access/' },
            { label: 'MCP write tools', link: '/admin-guide/mcp-write-tools/' },
            { label: 'Vault sync', link: '/admin-guide/vault-sync/' },
            { label: 'Maintenance windows', link: '/admin-guide/maintenance/' },
            { label: 'Backups', link: '/admin-guide/backups/' },
            { label: 'Upgrades', link: '/admin-guide/upgrades/' },
          ],
        },
        {
          label: 'Integrations',
          items: [
            { label: 'Home Assistant', link: '/integrations/home-assistant/' },
            { label: 'Proxmox VE', link: '/integrations/proxmox/' },
            { label: 'UniFi Network', link: '/integrations/unifi/' },
            { label: 'NUT UPS', link: '/integrations/nut/' },
            { label: 'Syncthing', link: '/integrations/syncthing/' },
            { label: 'REST JSON', link: '/integrations/rest/' },
            { label: 'MQTT broker', link: '/integrations/mqtt-broker/' },
            { label: 'MQTT JSON', link: '/integrations/mqtt-json/' },
            { label: 'Webhook (JSON)', link: '/integrations/webhook/' },
            { label: 'OpenObserve', link: '/integrations/openobserve/' },
            { label: 'Push contract', link: '/integrations/push/' },
          ],
        },
        {
          label: 'API reference',
          items: [
            { label: 'Overview', link: '/api-reference/overview/' },
            { label: 'Ingest and health', link: '/api-reference/ingest-health/' },
            { label: 'Rules and issues', link: '/api-reference/rules-issues/' },
            { label: 'Map', link: '/api-reference/map/' },
            { label: 'Checks', link: '/api-reference/checks/' },
            { label: 'Folders', link: '/api-reference/folders/' },
            { label: 'Containers', link: '/api-reference/containers/' },
            { label: 'Disks', link: '/api-reference/disks/' },
            { label: 'Storage', link: '/api-reference/storage/' },
            { label: 'Node holds', link: '/api-reference/holds/' },
            { label: 'Channels and deliveries', link: '/api-reference/channels/' },
            { label: 'Stack light', link: '/api-reference/stack-light/' },
            { label: 'Integrations', link: '/api-reference/integrations/' },
            { label: 'Status dashboard', link: '/api-reference/dashboard/' },
          ],
        },
        {
          label: 'Architecture',
          items: [
            { label: 'Data flow', link: '/architecture/overview/' },
            { label: 'Rule engine', link: '/architecture/engine/' },
            { label: 'Root-cause folding', link: '/architecture/folding/' },
            { label: 'Delivery outbox', link: '/architecture/outbox/' },
          ],
        },
        {
          label: 'Related',
          items: [
            { label: 'server-status docs', link: 'https://giovi321.github.io/server-status/', attrs: { target: '_blank' } },
          ],
        },
        {
          label: 'Development',
          items: [
            { label: 'Build', link: '/development/build/' },
            { label: 'Tests', link: '/development/tests/' },
            { label: 'CI', link: '/development/ci/' },
            { label: 'Releases', link: '/development/releases/' },
          ],
        },
      ],
    }),
  ],
});
