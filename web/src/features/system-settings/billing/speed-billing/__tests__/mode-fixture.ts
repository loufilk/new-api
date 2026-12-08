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
import type { BillingModeStatus } from '../mode-api'

export const billingModeFixture: BillingModeStatus = {
  target_mode: 'strict',
  revision: 4,
  updated_at: 1796688000,
  updated_by: 7,
  enabled: true,
  state: 'ready',
  ready: true,
  can_switch: true,
  nodes_ready: true,
  local: {
    capability: 1,
    runtime_ready: true,
    process_role: 'combined',
    gateway_ingress: true,
    settlement_worker: true,
    target_mode: 'strict',
    control_revision: 4,
  },
  nodes: [
    {
      node_name: 'gateway-east',
      online: true,
      capable: true,
      runtime_ready: true,
      ready: true,
      process_role: 'combined',
      gateway_ingress: true,
      settlement_worker: true,
      applied_mode: 'strict',
      applied_revision: 4,
    },
  ],
  accounts: {
    enrolled: 2,
    strict: 2,
    speed_first: 0,
    waiting: 0,
    blocked: 0,
    ready: true,
  },
}

export const disabledBillingModeFixture: BillingModeStatus = {
  ...billingModeFixture,
  enabled: false,
  state: 'disabled',
  ready: false,
  can_switch: false,
  nodes_ready: false,
  reason: 'Billing mode switching is not enabled on this node.',
  accounts: null,
  local: { ...billingModeFixture.local, capability: 0, runtime_ready: false },
  nodes: [],
}
