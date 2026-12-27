/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import type { SettingsBlockAddress } from './pages'

export type SettingsSearchGroup = {
  address: SettingsBlockAddress
  /** The tab or collapsed panel inside the block that shows these settings. */
  inside?: string
  /** The setting to point at while its value keeps these from showing. */
  shownBy?: string
  /** Names as they appear on the page; each one is a translation key. */
  settings: readonly string[]
}

/**
 * The name of every setting and where it is shown, for the search window. The
 * names are repeated here because reading them from the forms would download
 * every settings form for one search. A test compares this list with the forms,
 * so a new setting cannot be forgotten.
 */
export const SETTINGS_SEARCH_INDEX: readonly SettingsSearchGroup[] = [
  {
    address: 'site/system-info',
    settings: [
      'System Name',
      'Server Address',
      'Async Task Public Address',
      'Logo URL',
      'Documentation Link',
      'Footer',
      'About',
      'Home Page Content',
      'User Agreement',
      'Privacy Policy',
    ],
  },
  {
    address: 'site/header-navigation',
    settings: [
      'Home',
      'Console',
      'Channel status',
      'Docs',
      'About',
      'Model Square',
      'Require login to view models',
      'Rankings',
      'Require login to view rankings',
    ],
  },
  {
    address: 'site/sidebar-modules',
    settings: [
      'Chat area',
      'Text Generation',
      'Image Generation',
      'Console area',
      'Dashboard',
      'Token management',
      'Usage logs',
      'Audit Logs',
      'Drawing logs',
      'Task logs',
      'Personal area',
      'Wallet',
      'Profile',
      'Security & Access',
      'Admin area',
      'Channels',
      'Models',
      'Redeem codes',
      'Users',
      'System settings',
      'pool.title',
      'Enable account pool page',
    ],
  },
  {
    address: 'content/announcements',
    settings: ['Notice', 'Announcement content'],
  },
  {
    address: 'operations/email',
    settings: [
      'Email sending method',
      'Low balance reminder',
      'Support email notifications',
      'Enable support email notifications',
      'Administrator notification addresses',
      'Trusted site origin',
    ],
  },
  {
    address: 'operations/email',
    shownBy: 'Email sending method',
    settings: [
      'Sender email address',
      'Sender name',
      'Resend API key',
      'SMTP Host',
      'Port',
      'SMTP encryption',
      'Skip SMTP TLS certificate verification',
      'Force AUTH LOGIN',
      'Username',
      'From Address',
      'Password / Access Token',
    ],
  },
  {
    address: 'operations/email',
    shownBy: 'Low balance reminder',
    settings: ['Default reminder threshold'],
  },
  {
    address: 'auth/basic-auth',
    settings: [
      'Password Login',
      'Registration Enabled',
      'Password Registration',
      'Email Verification',
      'Email Domain Restriction',
      'Email Alias Restriction',
      'Email Domain Whitelist',
      'Bot Protection',
      'Enable Turnstile',
      'Site Key',
      'Secret Key',
    ],
  },
  { address: 'auth/oauth', settings: ['Custom OAuth'] },
  {
    address: 'auth/oauth',
    inside: 'Google',
    settings: ['Enable Google OAuth', 'Client ID', 'Client Secret'],
  },
  {
    address: 'auth/oauth',
    inside: 'GitHub',
    settings: ['Enable GitHub OAuth', 'Client ID', 'Client Secret'],
  },
  {
    address: 'auth/oauth',
    inside: 'Discord',
    settings: ['Enable Discord OAuth', 'Client ID', 'Client Secret'],
  },
  {
    address: 'auth/oauth',
    inside: 'OIDC',
    settings: [
      'Enable OIDC',
      'OIDC Display Name',
      'Client ID',
      'Client Secret',
      'Well-Known URL',
      'Authorization Endpoint (Optional)',
      'Token Endpoint (Optional)',
      'User Info Endpoint (Optional)',
    ],
  },
  {
    address: 'auth/oauth',
    inside: 'Telegram',
    settings: ['Enable Telegram OAuth', 'Client ID', 'Client Secret'],
  },
  {
    address: 'auth/oauth',
    inside: 'LinuxDO',
    settings: [
      'Enable LinuxDO OAuth',
      'Client ID',
      'Client Secret',
      'Minimum Trust Level',
    ],
  },
  {
    address: 'auth/oauth',
    inside: 'WeChat',
    settings: [
      'Enable WeChat Auth',
      'Server Address',
      'Server Token',
      'QR Code Image URL',
    ],
  },
  {
    address: 'auth/passkey',
    settings: [
      'Enable Passkey',
      'Passkey display name',
      'Primary Passkey domain',
      'Compatible Passkey domains',
      'User Verification',
      'Device Type Preference',
      'Allow Insecure Origins',
      'Allowed Passkey websites',
    ],
  },
  {
    address: 'billing/payment',
    inside: 'General',
    settings: [
      'Price (local currency / USD)',
      'Minimum top-up (USD)',
      'Payment methods',
      'Top-up amount options',
      'Amount discount',
    ],
  },
  {
    address: 'billing/payment',
    inside: 'Epay',
    settings: [
      'Epay endpoint',
      'Callback address',
      'Epay merchant ID',
      'Signature type',
      'Epay secret key',
    ],
  },
  {
    address: 'billing/payment',
    inside: 'Epay',
    shownBy: 'Signature type',
    settings: ['Merchant private key', 'Platform public key'],
  },
  {
    address: 'billing/payment',
    inside: 'Stripe',
    settings: [
      'API secret',
      'Webhook secret',
      'Price ID',
      'Unit price (local currency / USD)',
      'Minimum top-up (USD)',
      'Promotion codes',
    ],
  },
  {
    address: 'billing/payment',
    inside: 'Creem',
    settings: ['API Key', 'Webhook Secret', 'Test Mode', 'Products'],
  },
  {
    address: 'billing/payment',
    inside: 'Waffo Pancake',
    settings: [
      'Merchant ID',
      'API Private Key',
      'Checkout environment',
      'Payment return URL',
    ],
  },
  {
    address: 'billing/payment',
    inside: 'Waffo Pancake',
    shownBy: 'API Private Key',
    settings: ['Store', 'Product'],
  },
  {
    address: 'billing/payment',
    inside: 'Waffo',
    settings: [
      'Enable Waffo',
      'Sandbox mode',
      'API Key (Production)',
      'API Key (Sandbox)',
      'Merchant ID',
      'RSA Private Key (Production)',
      'RSA Private Key (Sandbox)',
      'Waffo Public Key (Production)',
      'Waffo Public Key (Sandbox)',
      'Currency',
      'Unit price (USD)',
      'Minimum top-up quantity',
      'Callback notification URL',
      'Payment return URL',
    ],
  },
  {
    address: 'billing/payment',
    inside: 'USDT recharge',
    settings: [
      'Enable USDT recharge',
      'Minimum recharge (CNY)',
      'Maximum recharge (CNY)',
      'USDT networks',
    ],
  },
  {
    address: 'billing/currency',
    settings: ['Display Mode', 'Display Token Statistics'],
  },
  {
    address: 'billing/currency',
    shownBy: 'Display Mode',
    settings: [
      'Quota Per Unit',
      'USD Exchange Rate',
      'CNY per USD',
      'Custom Currency Symbol',
      'Units per USD',
      'Display in Currency',
    ],
  },
  {
    address: 'billing/new-user-benefit',
    settings: [
      'Enable new user recharge benefit',
      'Require a verified email',
      'Require human verification',
      'Limit orders per network',
      'Check payment identity',
      'Payment amount (CNY)',
      'Total credit (CNY)',
      'Total benefit order limit',
      'Benefit order limit per 24 hours',
      'Benefit order limit per network per 24 hours',
      'Total bonus credit limit (CNY)',
    ],
  },
  { address: 'billing/checkin', settings: ['Enable check-in feature'] },
  {
    address: 'billing/checkin',
    shownBy: 'Enable check-in feature',
    settings: ['Minimum check-in quota', 'Maximum check-in quota'],
  },
  {
    address: 'billing/invitation',
    settings: ['Referral Rewards', 'Referral Reward Rate'],
  },
  {
    address: 'billing/quota',
    settings: [
      'Wallet pre-consume bypass threshold (USD)',
      'Request reservation estimate multiplier',
      'Pre-Consume for Free Models',
      'Top-Up Link',
    ],
  },
  {
    address: 'request-policies/routing',
    settings: [
      'Enable session affinity',
      'Update the session binding after a successful switch',
      'Keep the session binding when the channel is unavailable',
      'Session rules',
      'Maximum retries',
      'Auto-retry status codes',
    ],
  },
  {
    address: 'request-policies/routing',
    inside: 'Affinity cache settings',
    settings: ['Maximum cached sessions', 'Default session lifetime (seconds)'],
  },
  {
    address: 'request-policies/health',
    settings: [
      'Scheduled channel tests',
      'Channel test mode',
      'Test interval (minutes)',
      'Channel test concurrency',
      'Re-enable on success',
      'Disable on failure',
      'Health check timeout threshold (seconds)',
      'Auto-disable status codes',
      'Failure keywords',
    ],
  },
  {
    address: 'security/rate-limit',
    settings: [
      'Enable rate limiting',
      'Limit period',
      'Max requests per period',
      'Max successful requests',
      'Group-based rate limits',
      'Token Limits',
      'Maximum tokens per user',
    ],
  },
  {
    address: 'request-policies/filtering',
    settings: [
      'Enable filtering',
      'Inspect user prompts',
      'Groups exempt from local keyword checks',
      'Blocked keywords',
    ],
  },
  {
    address: 'models/global',
    settings: [
      'Public model owner',
      'Pass the request body through on every channel',
      'Models that skip thinking suffix processing',
      'ChatCompletions -> Responses Compatibility',
      'Policy JSON',
      'Keep-alive Ping',
      'Ping Interval (seconds)',
    ],
  },
  {
    address: 'models/claude',
    settings: [
      'Request Header Overrides',
      'Default Max Tokens',
      'Thinking Suffix Adapter',
      'Budget Tokens Ratio',
    ],
  },
  {
    address: 'models/gemini',
    settings: [
      'Safety Settings',
      'Version Overrides',
      'Supported Imagine Models',
      'Thinking Suffix Adapter',
      'Budget Tokens Ratio',
      'Enable FunctionCall thoughtSignature Fill',
      'Remove functionResponse.id field',
    ],
  },
  {
    address: 'models/grok',
    settings: ['Enable violation deduction', 'Violation deduction amount'],
  },
  {
    address: 'operations/logs',
    settings: [
      'Record quota usage',
      'Allow users to export logs',
      'Longest log time range (days)',
      'Keep finished tasks for (days)',
      'Cleanup Mode',
    ],
  },
  {
    address: 'operations/logs',
    shownBy: 'Cleanup Mode',
    settings: ['Files to Retain', 'Days to Retain'],
  },
  {
    address: 'operations/statistics',
    settings: [
      'Enable Data Dashboard',
      'Refresh interval (minutes)',
      'Default time granularity',
      'Model performance metrics',
      'Enable model performance metrics',
      'Flush interval (minutes)',
      'Aggregation bucket',
      'Retention days',
    ],
  },
  {
    address: 'auth/canvas',
    settings: [
      'Enable account linking and Canvas-only groups',
      'Canvas website',
      'Canvas API key name',
      'Shared secret',
      'Also create a text API key',
      'Text API key name',
      'Text models',
    ],
  },
  {
    address: 'auth/canvas',
    inside: 'Advanced settings',
    settings: [
      'Additional callback URLs',
      'Allowed account groups',
      'Canvas-only groups',
    ],
  },
  {
    address: 'content/drawing',
    settings: [
      'Enable drawing features',
      'Allow upstream callbacks',
      'Allow accountFilter parameter',
      'Rewrite callback URLs to the local server',
      'Clear mode flags in prompts',
      'Require job success before follow-up actions',
    ],
  },
  {
    address: 'operations/performance',
    settings: [
      'Enable Disk Cache',
      'Disk Cache Threshold (MB)',
      'Max Disk Cache Size (MB)',
      'Enable Performance Monitoring',
      'CPU Threshold (%)',
      'Memory Threshold (%)',
      'Disk Threshold (%)',
    ],
  },
  {
    address: 'operations/performance',
    shownBy: 'Enable Disk Cache',
    settings: ['Cache Directory'],
  },
  {
    address: 'operations/worker',
    settings: ['Worker URL', 'Worker Access Key', 'Allow HTTP image requests'],
  },
  {
    address: 'security/ssrf',
    settings: [
      'Enable SSRF Protection',
      'Allow Private IPs',
      'Domain Filter Mode',
      'Domain',
      'IP Filter Mode',
      'IP',
      'Allowed Ports',
      'Apply IP Filter to Resolved Domains',
    ],
  },
  {
    address: 'models/model-deployment',
    settings: ['Enable io.net deployments'],
  },
  {
    address: 'models/model-deployment',
    shownBy: 'Enable io.net deployments',
    settings: ['io.net API Key'],
  },
  {
    address: 'operations/behavior',
    settings: ['Default Collapse Sidebar', 'Demo Site Mode', 'Self-Use Mode'],
  },
]
