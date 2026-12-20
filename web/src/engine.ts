import { init, use } from 'echarts/core'
import { LineChart, HeatmapChart } from 'echarts/charts'
import { GridComponent, MarkAreaComponent, TooltipComponent, VisualMapContinuousComponent } from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'

use([CanvasRenderer, GridComponent, TooltipComponent, MarkAreaComponent, VisualMapContinuousComponent, LineChart, HeatmapChart])
export { init }
