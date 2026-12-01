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
export type StudioMediaType = 'image' | 'video' | 'audio'

/** Where an asset's bytes live. Blobs are kept in studio storage under `blobKey`. */
export type StudioAssetSource =
  | { type: 'blob'; blobKey: string; mime: string }
  | { type: 'url'; url: string }

export type StudioImageMode =
  | 'generate'
  | 'inpaint'
  | 'outpaint'
  | 'remove-background'
  | 'erase'
  | 'upscale'

export type StudioVideoMode = 'text' | 'image' | 'frames'

/** Everything needed to send the same request again ("做同款"). */
export type StudioRecipe =
  | {
      kind: 'image'
      mode: StudioImageMode
      prompt: string
      model: string
      ratio: string
      resolution: string
      count: number
      scale?: number
    }
  | {
      kind: 'video'
      mode: StudioVideoMode
      prompt: string
      model: string
      ratio: string
      resolution: string
      duration: number
      audio: boolean
    }

export type StudioAssetOrigin = {
  page: 'image' | 'video' | 'canvas'
  canvasId?: string
  canvasName?: string
  taskId?: string
}

export type StudioAsset = {
  id: string
  /** `work` is generated here; `material` was uploaded by the user. */
  kind: 'work' | 'material'
  mediaType: StudioMediaType
  name: string
  source: StudioAssetSource
  width?: number
  height?: number
  size?: number
  recipe?: StudioRecipe
  origin?: StudioAssetOrigin
  favorite: boolean
  createdAt: number
  updatedAt: number
  /** Set while the asset sits in the recycle bin. */
  deletedAt?: number
}

export type StudioCanvasNodeKind = 'text' | 'image' | 'video'

export type StudioCanvasNodeData = {
  kind: StudioCanvasNodeKind
  title: string
  /** Text body for text nodes, prompt for image and video nodes. */
  text: string
  model: string
  ratio: string
  resolution: string
  duration: number
  audio: boolean
  /** Asset shown by the node: an upload, a dragged asset or a generation. */
  assetId?: string
  taskId?: string
}

export type StudioCanvasNode = {
  id: string
  type: StudioCanvasNodeKind
  position: { x: number; y: number }
  data: StudioCanvasNodeData
}

export type StudioCanvasEdge = {
  id: string
  source: string
  target: string
}

export type StudioCanvasDocument = {
  nodes: StudioCanvasNode[]
  edges: StudioCanvasEdge[]
}

export type StudioCanvas = {
  id: string
  name: string
  document: StudioCanvasDocument
  /** Asset used as the card cover, when the canvas already has a result. */
  coverAssetId?: string
  templateId?: string
  favorite: boolean
  createdAt: number
  updatedAt: number
  deletedAt?: number
}

export type StudioTaskStatus =
  | 'queued'
  | 'running'
  | 'succeeded'
  | 'failed'
  | 'canceled'

/** Server-side handle that lets a reloaded page pick a task up again. */
export type StudioTaskRemote =
  | { kind: 'image-async'; id: string; expiresAt: number }
  | { kind: 'video'; id: string; group: string }

export type StudioTask = {
  id: string
  recipe: StudioRecipe
  status: StudioTaskStatus
  origin: StudioAssetOrigin
  remote?: StudioTaskRemote
  /** Task this one repeats after a failure. */
  retryOf?: string
  /** Browser that runs the task; other devices only display it. */
  deviceId?: string
  /** Last sign of life from that browser while the task is active. */
  heartbeatAt?: number
  /** 0-100, only reported by video tasks. */
  progress?: number
  /** Display string computed before submission; not a settled charge. */
  estimatedCost?: string
  /** English source sentence (an i18n key) or the server's own reason. */
  error?: string
  /** Billing is being reviewed upstream: retrying is not free. */
  billingReview?: boolean
  assetIds: string[]
  createdAt: number
  startedAt?: number
  finishedAt?: number
}

export type StudioNotificationKind = 'task' | 'balance' | 'system'

export type StudioNotification = {
  id: string
  kind: StudioNotificationKind
  /** i18n key (English source sentence). */
  title: string
  params?: Record<string, string | number>
  taskId?: string
  createdAt: number
  read: boolean
}

export type StudioTemplateKind = 'image' | 'video' | 'canvas'

export type StudioTemplateCategory =
  | 'ecommerce'
  | 'marketing'
  | 'drama'
  | 'anime'
  | 'photography'
  | 'logo'
  | 'education'

export type StudioTemplate = {
  id: string
  kind: StudioTemplateKind
  category: StudioTemplateCategory
  /** i18n key. */
  title: string
  /** i18n key. */
  description: string
  /** Prompts are creative input, kept in the language they were written in. */
  prompt: string
  /** Model family the template was tuned for; shown as a hint only. */
  suitedModel: string
  ratio: string
  resolution: string
  count?: number
  duration?: number
  /** i18n keys describing what the user has to bring. */
  materials: string[]
  /** Two CSS colors for the generated cover. */
  cover: [string, string]
  recommended: number
  publishedAt: string
  /** Canvas templates only. */
  document?: StudioCanvasDocument
}

export type StudioSection =
  | 'home'
  | 'image'
  | 'video'
  | 'canvas'
  | 'templates'
  | 'assets'
