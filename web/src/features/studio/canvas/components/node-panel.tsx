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
import { useId } from 'react'
import { useTranslation } from 'react-i18next'

import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'

import { StudioCatalogGate } from '../../components/catalog-gate'
import type { StudioCanvasNodeData } from '../../types'
import { NodeGeneration, type NodeGenerationProps } from './node-generation'

type CanvasNodePanelProps = Omit<NodeGenerationProps, 'onChange'> & {
  /** `commit: false` while typing; the blur commits one undo step. */
  onChange: (patch: Partial<StudioCanvasNodeData>, commit: boolean) => void
  onCommit: () => void
}

/** Right panel of the editor for the single selected node. */
export function CanvasNodePanel(props: CanvasNodePanelProps) {
  const { t } = useTranslation()
  const textId = useId()
  const data = props.node.data
  const isText = data.kind === 'text'

  return (
    <aside
      aria-label={t('Node settings')}
      className='bg-background flex w-64 shrink-0 flex-col gap-3 overflow-y-auto border-s p-3 lg:w-72'
    >
      <h2 className='truncate text-sm font-semibold' title={data.title}>
        {data.title}
      </h2>
      <div className='flex flex-col gap-1.5'>
        <Label htmlFor={textId}>{isText ? t('Text') : t('Prompt text')}</Label>
        <Textarea
          id={textId}
          className='max-h-60 min-h-24'
          value={data.text}
          placeholder={
            isText
              ? t('Write text that connected nodes can use.')
              : t('Describe what this node should generate.')
          }
          onChange={(event) =>
            props.onChange({ text: event.target.value }, false)
          }
          onBlur={props.onCommit}
        />
      </div>
      {isText ? (
        <p className='text-muted-foreground text-xs'>
          {t(
            'Connect this node to an image or video node to add its text to that prompt.'
          )}
        </p>
      ) : (
        <>
          <p className='text-muted-foreground text-xs'>
            {t(
              'Connected text nodes are added to the prompt; connected images are used as references.'
            )}
          </p>
          <StudioCatalogGate compact>
            <NodeGeneration
              node={props.node}
              document={props.document}
              canvasId={props.canvasId}
              onChange={(patch) => props.onChange(patch, true)}
            />
          </StudioCatalogGate>
        </>
      )}
    </aside>
  )
}
