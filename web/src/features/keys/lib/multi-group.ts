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
import type { ApiKeyGroupRoute } from '../types'

export type GroupRouteDraft = { group: string; all: boolean; models: string[] }

/**
 * Groups of one key in the order they were added. `owners` holds the group the
 * customer chose for a model name that more than one of these groups offers.
 */
export type MultiGroupDraft = {
  routes: GroupRouteDraft[]
  owners: ReadonlyMap<string, string>
}

/** Models each group offers now. A group is absent while its list is loading. */
export type GroupCatalogue = ReadonlyMap<string, readonly string[]>

export const EMPTY_MULTI_GROUP: MultiGroupDraft = {
  routes: [],
  owners: new Map(),
}

export function draftFromGroupRoutes(
  routes: readonly ApiKeyGroupRoute[]
): MultiGroupDraft {
  return {
    routes: routes.map(({ group, all, models }) => ({
      group,
      all,
      // Names assigned to a group that takes everything are only choices
      // between groups; a selection exists only for a restricted group.
      models: all ? [] : models,
    })),
    owners: new Map(
      routes.flatMap(({ group, models }) =>
        models.map((model) => [model, group] as const)
      )
    ),
  }
}

export function toggleGroup(
  draft: MultiGroupDraft,
  group: string
): MultiGroupDraft {
  if (!draft.routes.some((route) => route.group === group)) {
    return {
      ...draft,
      routes: [...draft.routes, { group, all: true, models: [] }],
    }
  }
  return {
    routes: draft.routes.filter((route) => route.group !== group),
    owners: new Map([...draft.owners].filter(([, owner]) => owner !== group)),
  }
}

export function updateGroupRoute(
  draft: MultiGroupDraft,
  next: GroupRouteDraft
): MultiGroupDraft {
  return {
    ...draft,
    routes: draft.routes.map((route) =>
      route.group === next.group ? next : route
    ),
  }
}

function groupsOffering(
  draft: MultiGroupDraft,
  model: string,
  catalogue: GroupCatalogue
): GroupRouteDraft[] {
  return draft.routes.filter((route) =>
    route.all
      ? draft.owners.get(model) === route.group ||
        catalogue.get(route.group)?.includes(model)
      : route.models.includes(model)
  )
}

export type SharedModel = { model: string; owner: string; groups: string[] }

/**
 * Models that more than one group of the key offers, each with the one group
 * that will answer it. Without a choice, a group picked for this very model
 * wins over a group that takes everything; then the first added group wins.
 */
export function sharedModels(
  draft: MultiGroupDraft,
  catalogue: GroupCatalogue
): SharedModel[] {
  const names = new Set<string>(draft.owners.keys())
  for (const route of draft.routes) {
    const offered = route.all ? catalogue.get(route.group) : route.models
    for (const model of offered ?? []) names.add(model)
  }
  const shared: SharedModel[] = []
  for (const model of [...names].sort()) {
    const offering = groupsOffering(draft, model, catalogue)
    if (offering.length < 2) continue
    const chosen = offering.find(
      (route) => route.group === draft.owners.get(model)
    )
    const owner = chosen ?? offering.find((route) => !route.all) ?? offering[0]
    shared.push({
      model,
      owner: owner.group,
      groups: offering.map((route) => route.group),
    })
  }
  return shared
}

/** Assigns every shared model to its group with the lowest numeric rate. */
export function chooseLowestRates(
  draft: MultiGroupDraft,
  shared: readonly SharedModel[],
  rates: ReadonlyMap<string, number>
): MultiGroupDraft {
  const owners = new Map(draft.owners)
  const rate = (group: string) => rates.get(group) ?? Number.POSITIVE_INFINITY
  for (const { model, owner, groups } of shared) {
    owners.set(
      model,
      groups.reduce(
        (best, group) => (rate(group) < rate(best) ? group : best),
        owner
      )
    )
  }
  return { ...draft, owners }
}

/**
 * The assignment to save. Every shared model is written down with its group,
 * so its price stays what the customer saw even if a group changes later.
 */
export function toGroupRoutes(
  draft: MultiGroupDraft,
  shared: readonly SharedModel[]
): ApiKeyGroupRoute[] {
  const owners = new Map(draft.owners)
  for (const { model, owner } of shared) owners.set(model, owner)
  const sharedNames = new Set(shared.map(({ model }) => model))
  return draft.routes.map(({ group, all, models }) => {
    const assigned = all
      ? [...owners.keys()].filter((model) => owners.get(model) === group)
      : models.filter(
          (model) => !sharedNames.has(model) || owners.get(model) === group
        )
    return { group, all, models: assigned.sort() }
  })
}
