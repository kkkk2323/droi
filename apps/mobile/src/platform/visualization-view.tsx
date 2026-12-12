// Sandboxed inline WebView for `<droid-visualization>` fragments on iOS.
import {
  buildVisualizationDocument,
  clampVisualizationHeight,
  VIS_DEFAULT_HEIGHT,
  VIS_HEIGHT_MSG,
  type VisualizationThemeTokens,
} from '@droi/daemon-layer/visualization'
import { useId, useMemo, useState } from 'react'
import { StyleSheet, View } from 'react-native'
import { WebView, type WebViewMessageEvent } from 'react-native-webview'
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

  const documentHtml = useMemo(
    () =>
      buildVisualizationDocument(html, {
        id,
        theme: toVisualizationTheme(colors, scheme),
      }),
    [html, id, colors, scheme],
  )

  const handleMessage = (event: WebViewMessageEvent) => {
    try {
      const parsed: unknown = JSON.parse(event.nativeEvent.data)
      if (
        typeof parsed === 'object' &&
        parsed !== null &&
        (parsed as { type?: unknown }).type === VIS_HEIGHT_MSG &&
        (parsed as { id?: unknown }).id === id &&
        typeof (parsed as { height?: unknown }).height === 'number'
      ) {
        setHeight(clampVisualizationHeight((parsed as { height: number }).height))
      }
    } catch {
      // Ignore malformed messages from untrusted fragment scripts.
    }
  }

  return (
    <View
      accessible
      accessibilityRole="none"
      accessibilityLabel={title ?? 'Interactive visualization'}
      style={[styles.frame, { height }]}
    >
      <WebView
        originWhitelist={['about:*', 'data:*']}
        source={{ html: documentHtml }}
        scrollEnabled={false}
        bounces={false}
        javaScriptEnabled
        domStorageEnabled={false}
        allowsLinkPreview={false}
        onShouldStartLoadWithRequest={(req) =>
          req.url === 'about:blank' || req.url.startsWith('data:')
        }
        onMessage={handleMessage}
        style={styles.webview}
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
  webview: {
    flex: 1,
    backgroundColor: 'transparent',
  },
})
