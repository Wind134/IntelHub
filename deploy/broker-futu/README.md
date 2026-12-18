# deploy/broker-futu

Single-active Python sidecar encapsulating Futu OpenD & `futu-api` (Apache-2.0):

1. **Single-Active Lock (`SingleActiveLock`)**: Ensures only one `broker-futu` / `FutuOpenD` controller runs on the static-IP primary VPS; standby nodes must NEVER enable this service.
2. **300-Slot `QuotaPool`**: Reserves 60 pinned + 180 dynamic LRU + 60 cooldown slots so `SubType.K_1M` churn handles Futu's 1-minute unsubscribe release delay without quota errors.
3. **`SnapshotThrottler`**: Chunks market snapshots to <=400 symbols/call within 60 requests / 30s.
4. **Simulated Stop Watcher (`SimulatedStopWatcher`)**: Triggers protective exits on `TrdEnv.SIMULATE` on closed 1m bars.
5. **`TrdEnv` Real-Time Guard**: Reports `/trd-env` so Go's `Gateway` refuses `REAL` orders whenever `DryRunOnly=true`.
