## Forge 48b-3: a funnel's labels let clicks through
`mui.chart`'s funnel draws its value labels with `pointerEvents: none`, so a click in a stage's middle sends `select` like a click on its edge (the Dashboards app's drill-down).
