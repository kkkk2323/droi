// Sandboxed inline iframe for `<droid-visualization>` fragments on the web build
// (also exercised by Playwright E2E tests).
import {
  buildVisualizationDocument,
  clampVisualizationHeight,
  VIS_DEFAULT_HEIGHT,
  VIS_HEIGHT_MSG,
  VIS_THEME_MSG,
  visualizationTokenMap,
  type VisualizationThemeTokens,
} from '@droi/daemon-layer/visualization'
import { useEffect, useId, useMemo, useRef, useState } from 'react'
import { StyleSheet, View } from 'react-native'
import { radius } from '../ui/theme'
import { useColors, useColorSchemeName } from '../ui/use-colors'

function toVisualizationTheme(
  colors: ReturnType<typeof useColors>,
  scheme: 'light' | 'dark',
): VisualizationThemeTokens {
  return {
    scheme,
    text: colors.foreground,
    textSecondary: colors.mutedForeground,
    surface: colors.card,
    surfaceRaised: colors.popover,
    hover: colors.muted,
    border: colors.border,
    borderStrong: colors.input,
    accent: colors.unread,
    accentInk: colors.primaryForeground,
    codeBg: colors.codeBackground,
    success: colors.success,
    warning: colors.attention,
    error: colors.destructiveForeground,
  }
}

export function VisualizationView({ html, title }: { html: string; title?: string }) {
  const id = useId()
  const colors = useColors()
  const scheme = useColorSchemeName()
  const [height, setHeight] = useState(VIS_DEFAULT_HEIGHT)
  const iframeRef = useRef<HTMLIFrameElement | null>(null)

  const theme = useMemo(() => toVisualizationTheme(colors, scheme), [colors, scheme])
  const [initialTheme] = useState(theme)

  // Rebuild srcDoc only when the HTML fragment itself changes; theme switches
  // are pushed via postMessage so charts do not lose interactive state.
  const documentHtml = useMemo(
    () =>
      buildVisualizationDocument(html, {
        id,
        theme: initialTheme,
      }),
    [html, id, initialTheme],
  )

  useEffect(() => {
    const onMessage = (event: MessageEvent) => {
      const data: unknown = event.data
      if (
        typeof data === 'object' &&
        data !== null &&
        (data as { type?: unknown }).type === VIS_HEIGHT_MSG &&
        (data as { id?: unknown }).id === id &&
        typeof (data as { height?: unknown }).height === 'number'
      ) {
        setHeight(clampVisualizationHeight((data as { height: number }).height))
      }
    }
    window.addEventListener('message', onMessage)
    return () => window.removeEventListener('message', onMessage)
  }, [id])

  useEffect(() => {
    const win = iframeRef.current?.contentWindow
    if (!win) return
    win.postMessage(
      { type: VIS_THEME_MSG, scheme: theme.scheme, tokens: visualizationTokenMap(theme) },
      '*',
    )
  }, [theme])

  return (
    <View style={[styles.frame, { height }]}>
      <iframe
        ref={iframeRef}
        title={title ?? 'Interactive visualization'}
        sandbox="allow-scripts"
        srcDoc={documentHtml}
        style={{
          width: '100%',
          height: '100%',
          border: 'none',
          backgroundColor: 'transparent',
          display: 'block',
        }}
      />
    </View>
  )
}

const styles = StyleSheet.create({
  frame: {
    width: '100%',
    borderRadius: radius.md,
    overflow: 'hidden',
  },
})
