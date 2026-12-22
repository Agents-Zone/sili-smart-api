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
import type { TFunction } from 'i18next'

import { createSectionRegistry } from '@/features/system-settings/utils/section-registry'
import { ROLE } from '@/lib/roles'

/**
 * Dashboard page section definitions
 */
const DASHBOARD_SECTIONS = [
  {
    id: 'overview',
    titleKey: 'Overview',
    build: () => null,
  },
  {
    id: 'tokens',
    titleKey: 'Token Analytics',
    adminOnly: true,
    build: () => null,
  },
  {
    id: 'models',
    titleKey: 'Model Call Analytics',
    build: () => null,
  },
  {
    id: 'flow',
    titleKey: 'Flow',
    build: () => null,
  },
  {
    id: 'users',
    titleKey: 'User Analytics',
    adminOnly: true,
    build: () => null,
  },
] as const

export type DashboardSectionId = (typeof DASHBOARD_SECTIONS)[number]['id']

// Derived from the registry's adminOnly flags so visibility knowledge has a
// single source of truth.
export const ADMIN_ONLY_SECTIONS: ReadonlySet<DashboardSectionId> = new Set(
  DASHBOARD_SECTIONS.flatMap((section) =>
    'adminOnly' in section && section.adminOnly ? [section.id] : []
  )
)

const dashboardRegistry = createSectionRegistry<
  DashboardSectionId,
  Record<string, never>,
  []
>({
  sections: DASHBOARD_SECTIONS,
  defaultSection: 'overview',
  basePath: '/dashboard',
  urlStyle: 'path',
})

export const DASHBOARD_SECTION_IDS = dashboardRegistry.sectionIds
export const DASHBOARD_DEFAULT_SECTION = dashboardRegistry.defaultSection

/**
 * Landing section for /dashboard: admins go straight to token analytics,
 * everyone else (and unknown roles) lands on the public overview.
 */
export function getDashboardDefaultSection(role?: number): DashboardSectionId {
  return role != null && role >= ROLE.ADMIN ? 'tokens' : 'overview'
}

export function getDashboardSectionNavItems(
  t: TFunction,
  options?: { isAdmin?: boolean }
) {
  const all = dashboardRegistry.getSectionNavItems(t)
  if (options?.isAdmin) return all
  return all.filter(
    (_, idx) =>
      !(
        'adminOnly' in DASHBOARD_SECTIONS[idx] &&
        DASHBOARD_SECTIONS[idx].adminOnly
      )
  )
}
