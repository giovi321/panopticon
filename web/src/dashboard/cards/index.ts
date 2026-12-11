import { registerCard } from "@/dashboard/registry"
import { containersCard } from "./containers"
import { disksCard } from "./disks"
import { estateLightCard } from "./estate-light"
import { figuresCard } from "./figures"
import { gaugeCard } from "./gauge"
import { hostsCard } from "./hosts"
import { minimapCard } from "./minimap"
import { storageCard } from "./storage"
import { issuesCard } from "./issues"
import { statCard } from "./stat"
import { timeseriesCard } from "./timeseries"

// Every card type, in picker order within each group. A new type is one
// registerCard line here plus its entry in internal/dashboard/dashboard.go.
registerCard(issuesCard)
registerCard(estateLightCard)
registerCard(hostsCard)
registerCard(containersCard)
registerCard(disksCard)
registerCard(storageCard)
registerCard(minimapCard)
registerCard(gaugeCard)
registerCard(statCard)
registerCard(figuresCard)
registerCard(timeseriesCard)
