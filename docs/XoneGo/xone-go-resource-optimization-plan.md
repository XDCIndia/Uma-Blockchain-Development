# Xone-Go Phase 2 — Safe Resource Optimisation Plan

**Date:** 2026-11-17  
**Author:** Hermes Agent (read-only audit)  
**Status:** AWAITING APPROVAL — NO CHANGES APPLIED  
**Target:** Prepare 8 GB WSL machine for Xone-Go Phase 2 seven-day stability test

---

## Executive Summary

| Finding | Impact |
|---------|--------|
| WSL RAM allocation is **3.7 GB**, not 8 GB | **CRITICAL** — insufficient for multi-client testing |
| Windows host has **only ~370 MB free** of 8 GB | WSL cannot dynamically grow beyond ~3.7 GB |
| **Zero blockchain clients** currently running | Clean baseline; no active network to disturb |
| OpenClaw gateway consumes **~315 MB** RAM | Largest single optimization opportunity |
| Chrome + ChatGPT + Telegram on Windows consume **~1.5 GB** | Can free ~800 MB by closing browser tabs/apps |
| Page cache holds **~1.9 GB** reclaimable memory | Zero-risk RAM recovery available |
| Docker Desktop already stopped | Already optimized |
| Disk has **910 GB free** | No disk constraint |

**Verdict:** The current 8 GB machine **CAN** support Xone-Go Phase 2 testing, but **ONLY IF**:
1. Windows-side memory is freed (close Chrome/ChatGPT/Telegram tabs)
2. WSL allocation is increased to 5-6 GB via `.wslconfig`
3. OpenClaw is stopped during testing
4. Page cache is cleared before starting the test

---

## 1. Current Resource Baseline

### 1.1 Hardware

| Component | Specification | Notes |
|-----------|-------------|-------|
| CPU | Intel Core i5-9300H @ 2.40GHz | 4 cores / 8 threads, hyperthreading |
| Physical RAM | 8 GB (7.85 GB visible) | DDR4, likely 2666 MHz |
| Storage | ~1 TB total (C: 477 GB + WSL 1007 GB) | NVMe/SSD assumed |
| OS | Windows 10 (Build 19045.2538) | WSL2 backend |

### 1.2 WSL Allocation (Current)

| Metric | Value | Source |
|--------|-------|--------|
| WSL Total RAM | 3,929,760 KB (~3.75 GB) | `/proc/meminfo` MemTotal |
| WSL Available RAM | 2,809,592 KB (~2.68 GB) | `/proc/meminfo` MemAvailable |
| WSL Swap Total | 1,048,576 KB (1.0 GB) | `/proc/swaps` |
| WSL Swap Used | 116 KB (effectively zero) | `/proc/swaps` |
| WSL cgroup limit | `max` (no limit) | `/sys/fs/cgroup/memory.max` |
| `.wslconfig` | **NOT FOUND** | No manual memory limit set |
| Swappiness | 60 | `/proc/sys/vm/swappiness` |
| Overcommit | 0 (heuristic) | `/proc/sys/vm/overcommit_memory` |

### 1.3 Memory Breakdown (Current)

| Category | Size | % of WSL RAM | Reclaimable? |
|----------|------|--------------|--------------|
| User processes RSS | 690.8 MB | 18.0% | No (needed) |
| Root/system RSS | 213.8 MB | 5.5% | No (system) |
| Page cache (Buffers + Cached) | ~1.9 GB | 49.0% | **YES** |
| Free | 1.1 GB | 28.0% | N/A |
| **Total used (excluding cache)** | ~1.1 GB | 29.0% | — |
| **Total available** | ~2.7 GB | 70.0% | — |

### 1.4 Windows Host Memory (Current)

| Metric | Value | Source |
|--------|-------|--------|
| Total physical RAM | 8,225,972 KB (~7.84 GB) | `wmic OS get TotalVisibleMemorySize` |
| Free physical RAM | 369,564 KB (~361 MB) | `wmic OS get FreePhysicalMemory` |
| Used by Windows processes | ~7.48 GB | `tasklist.exe` sum |
| Used by `vmmemWSL` | ~3.06 GB | WSL VM process |

**Top Windows Memory Consumers:**

| Process | Memory (MB) | Can Close? | Notes |
|---------|-------------|------------|-------|
| vmmemWSL | 2,978.6 | N/A | WSL VM — grows with WSL usage |
| chrome.exe (12680) | 626.9 | **YES** | Browser tab |
| ChatGPT Classic.exe (16052) | 348.1 | **YES** | Desktop app |
| Telegram.exe | 197.9 | **YES** | Messaging app |
| chrome.exe (10132) | 126.1 | **YES** | Browser tab |
| MsMpEng.exe | 115.8 | No | Windows Defender |
| ChatGPT Classic.exe (15108) | 105.0 | **YES** | Desktop app |
| chrome.exe (3864) | 80.5 | **YES** | Browser tab |
| explorer.exe | 73.7 | No | Windows shell |
| BingWallpaper.exe | 71.7 | **YES** | Wallpaper app |

**Windows memory that can be freed by closing apps:** ~1.5 GB

### 1.5 Running Processes (WSL)

| PID | User | Process | RSS (MB) | %MEM | CPU% | Notes |
|-----|------|---------|----------|------|------|-------|
| 373 | bhatg | `node` (OpenClaw gateway) | **314.7** | 8.0% | 4.5% | Port 18789/18791 |
| 372 | bhatg | `python` (Hermes gateway) | **228.4** | 5.8% | 4.7% | Hermes CLI |
| 605 | bhatg | `python3` (Hermes TUI) | **109.7** | 2.7% | 0.8% | Active terminal |
| 220 | root | `snapd` | 41.3 | 1.0% | 1.3% | Snap daemon |
| 304 | root | `unattended-upgrade` | 31.9 | 0.8% | 0.6% | Shutdown watcher |
| 215 | root | `networkd-dispatcher` | 29.0 | 0.7% | 0.6% | Network events |
| 50 | root | `systemd-journald` | 16.9 | 0.4% | 0.6% | Logging |
| 1 | root | `/sbin/init` | 15.1 | 0.3% | 1.8% | PID 1 |
| 228 | root | `wsl-pro-service` | 14.7 | 0.3% | 0.2% | Ubuntu Pro bridge |
| 85 | systemd+ | `systemd-resolved` | 14.1 | 0.3% | 0.4% | DNS resolver |
| 308 | bhatg | `systemd --user` | 13.1 | 0.3% | 0.0% | User manager |
| 89 | root | `systemd-udevd` | 11.8 | 0.3% | 0.7% | Device manager |
| 182 | root | `snapfuse` | 11.5 | 0.2% | 0.3% | Snap mount |
| 222 | root | `systemd-logind` | 9.3 | 0.2% | 0.2% | Login manager |
| 283 | _chrony | `chronyd` | 6.1 | 0.1% | 0.1% | NTP sync |
| 250 | syslog | `rsyslogd` | 5.8 | 0.1% | 0.1% | System logging |

**Total user processes:** 690.8 MB  
**Total root processes:** 213.8 MB  
**Grand total RSS:** ~905 MB (~23% of 3.75 GB WSL RAM)

### 1.6 Running Services (WSL)

| Service | Status | Memory | Can Stop? | Risk |
|---------|--------|--------|-----------|------|
| Hermes Agent gateway | Running | ~316 MB | ❌ NO | Needed for this session |
| OpenClaw gateway | Running | ~315 MB | ✅ YES | Low — if not actively used |
| snapd | Running | ~41 MB | ⚠️ CAUTION | May break snap packages |
| unattended-upgrades | Running | ~32 MB | ✅ YES | Very low — prevents auto-updates |
| chronyd | Running | ~6 MB | ❌ NO | Time sync critical |
| rsyslogd | Running | ~6 MB | ❌ NO | Logging needed |
| wsl-pro-service | Running | ~15 MB | ❌ NO | System bridge |
| systemd-resolved | Running | ~14 MB | ❌ NO | DNS needed |
| Docker Desktop | **STOPPED** | 0 MB | N/A | Already optimized |

### 1.7 Scheduled Tasks / Cron

| Task | Schedule | Status | Memory Impact |
|------|----------|--------|---------------|
| Hermes: "Progress Update Every 10 Minutes" | */10 * * * * | ✅ Active | Spawns ~50 MB per run |
| Hermes: "xdc-v2-transition-monitor" | */5 * * * * | ✅ Active | Spawns ~50 MB per run |
| Hermes: "xdc-v2-capture" | */2 * * * * | ❌ Paused | None |
| systemd-tmpfiles-clean | Periodic | ✅ Active | Minimal |
| logrotate | Periodic | ✅ Active | Minimal |
| apt-daily-upgrade | Daily | ✅ Active | May spike CPU/RAM |
| apt-daily | Daily | ✅ Active | May spike CPU/RAM |

**Note:** The two active Hermes cron jobs spawn Python processes every 5-10 minutes. Each run may consume ~50 MB temporarily. During a 7-day stability test, these will cause periodic memory spikes.

### 1.8 Disk Space

| Filesystem | Size | Used | Avail | Use% |
|-----------|------|------|-------|------|
| WSL root (`/`) | 1007 GB | 47 GB | **910 GB** | 5% |
| Windows C: | 477 GB | 255 GB | 222 GB | 54% |

**Large directories in WSL home:**

| Path | Size | Type | Safe to Delete? |
|------|------|------|-----------------|
| `~/projects/ItWorksinMyLocal` | 8.3 GB | Active project | ❌ NO — chain 8669409671 |
| `~/projects/reth-hegota-study` | 6.3 GB | Research data | ⚠️ NEEDS APPROVAL |
| `~/projects/ItWorksinMyLocal-clean` | 1.6 GB | Fresh work directory | ❌ NO — active workspace |
| `~/xdc-geth-exact` | 1.4 GB | Git repo | ❌ NO — source code |
| `~/projects/xdc-v2-experiment-fixed-02` | 965 MB | Experiment data | ⚠️ NEEDS APPROVAL |
| `~/.hermes/state.db` | 944 MB | Hermes memory | ❌ NO — agent state |
| `~/projects/erigon-xdc` | 714 MB | Git repo | ❌ NO — source code |

**Large files (potential cleanup targets):**

| File | Size | Type | Safe to Delete? |
|------|------|------|-----------------|
| `~/.cache/reth/logs/8669409671/reth.log.{1-5}` | ~1.0 GB | Old logs | ✅ YES — safe |
| `ItWorksinMyLocal/bin/besu/.download-besu-latest.tar.gz` | 342 MB | Installer | ✅ YES — safe |
| `ItWorksinMyLocal/nodes/*/db/mdbx.dat` | 16+ GB | Blockchain DB | ❌ NO — chain data |

---

## 2. Identified Bottlenecks

### 2.1 RAM Bottleneck — CRITICAL

**Root cause:** WSL2 dynamically allocates memory from Windows free physical RAM. Windows currently has only ~361 MB free, so WSL is capped at ~3.7 GB. Even though the machine has 8 GB physical RAM, WSL cannot access the portion consumed by Windows processes.

**Evidence:**
- Windows TotalVisibleMemorySize: 8,225,972 KB
- Windows FreePhysicalMemory: 369,564 KB
- WSL MemTotal: 3,929,760 KB
- `vmmemWSL` process on Windows: 2,978.6 MB

**Impact:** Xone-Go Phase 2 with monitoring tools will require ~4-6 GB. Current 3.7 GB is insufficient for stable 7-day operation.

### 2.2 Background Process Overhead — MODERATE

OpenClaw gateway consumes 315 MB RSS. Hermes gateway consumes 228 MB. Combined with TUI at 110 MB, the agent infrastructure alone uses ~653 MB (17% of WSL RAM). While Hermes is essential, OpenClaw appears to be an optional service.

### 2.3 Periodic Cron Job Spikes — LOW

Two active Hermes cron jobs spawn Python processes every 5-10 minutes. Each transient process consumes ~50 MB. Over a 7-day test, these could interfere with memory-sensitive stability measurements.

### 2.4 Page Cache Pressure — LOW

Linux page cache holds ~1.9 GB. While reclaimable, aggressive cache eviction can cause I/O stalls during blockchain sync operations. Best practice is to clear cache before starting a long stability test.

### 2.5 CPU Bottleneck — NONE

8 logical cores available. Load average 0.62 (1-min). No CPU-intensive processes running. CPU is not a constraint.

---

## 3. Proposed Optimisations

### 3.1 RAM Optimisation

#### Step A: Stop OpenClaw Gateway (Recommended)

| Property | Value |
|----------|-------|
| **Action** | Stop OpenClaw Node.js gateway process (PID 373) |
| **Command** | `kill 373` or `systemctl --user stop openclaw` |
| **RAM freed** | ~315 MB |
| **Risk** | LOW — OpenClaw appears unused; no blockchain dependency |
| **Reversibility** | Easy — can restart with `openclaw gateway --port 18789` |
| **Evidence** | Process listening on ports 18789/18791, no active connections observed |

**Rationale:** OpenClaw is a separate AI agent gateway. It is not required for Xone-Go testing. Stopping it frees 8% of WSL RAM with minimal risk.

#### Step B: Disable Unattended Upgrades (Recommended)

| Property | Value |
|----------|-------|
| **Action** | Stop and mask `unattended-upgrades.service` |
| **Command** | `sudo systemctl stop unattended-upgrades && sudo systemctl mask unattended-upgrades` |
| **RAM freed** | ~32 MB (process) + prevents CPU/RAM spikes |
| **Risk** | VERY LOW — system will not auto-update during 7-day test |
| **Reversibility** | `sudo systemctl unmask unattended-upgrades && sudo systemctl start unattended-upgrades` |

**Rationale:** Prevents unexpected apt/upgrade processes from consuming resources during the stability test.

#### Step C: Clear Page Cache (Recommended Before Test)

| Property | Value |
|----------|-------|
| **Action** | Drop Linux page cache |
| **Command** | `sudo sync && sudo echo 1 > /proc/sys/vm/drop_caches` |
| **RAM freed** | ~1.9 GB (reclaimable cache) |
| **Risk** | ZERO — cache will rebuild naturally; no data loss |
| **Reversibility** | N/A — cache repopulates automatically |

**Rationale:** Frees maximum available RAM before starting the 7-day test. Linux will rebuild cache as needed.

#### Step D: Pause Non-Essential Hermes Cron Jobs (Recommended During Test)

| Property | Value |
|----------|-------|
| **Action** | Pause "Progress Update Every 10 Minutes" and "xdc-v2-transition-monitor" |
| **Command** | `hermes cron pause 2d128da9ebb8` and `hermes cron pause e91765b0e2f3` |
| **RAM freed** | ~100 MB (prevents periodic spikes) |
| **Risk** | LOW — no critical monitoring lost; Xone-Go has its own monitoring |
| **Reversibility** | `hermes cron resume <job_id>` |

**Rationale:** Eliminates periodic Python process spawns that could interfere with stability measurements.

#### Step E: Stop Windows Memory Hogs (Recommended)

| Property | Value |
|----------|-------|
| **Action** | Close Chrome tabs, ChatGPT Classic, Telegram, BingWallpaper on Windows |
| **RAM freed** | ~1.5 GB on Windows host |
| **Risk** | LOW — user can reopen apps |
| **Reversibility** | Restart apps |

**Rationale:** Freeing Windows RAM allows WSL2 to dynamically allocate more memory. This is the **single most impactful optimization** — without it, WSL remains capped at ~3.7 GB.

#### Estimated Total RAM Available After Optimisation

| Source | Est. RAM Freed |
|--------|----------------|
| Stop OpenClaw | ~315 MB |
| Disable unattended-upgrades | ~32 MB |
| Clear page cache | ~1,900 MB |
| Pause Hermes crons | ~100 MB |
| **WSL subtotal** | **~2,347 MB** |
| Close Windows apps | ~1,500 MB (enables WSL growth) |
| **Potential WSL total** | **~6.0 GB** |

> **Note:** Estimates are based on current `ps aux` and `/proc/meminfo` readings. Actual savings may vary ±10%.

---

### 3.2 CPU Optimisation

**Finding:** CPU is NOT a bottleneck. 8 cores, load average < 1.0, no CPU-intensive processes.

**Safe optimisations (optional):**

| Action | CPU Impact | Risk |
|--------|-----------|------|
| Stop OpenClaw | Frees ~4.5% CPU | Low |
| Disable unattended-upgrades | Prevents CPU spikes | Very low |
| Pause Hermes crons | Frees ~5.7% periodic CPU | Low |
| Reduce snapd polling | Minimal | Caution |

**No CPU bottleneck identified.** All proposed CPU optimisations are incidental to RAM optimisations.

---

### 3.3 WSL Optimisation

#### Current State

| Setting | Current | Recommended | Risk |
|---------|---------|-------------|------|
| WSL RAM | 3.7 GB (dynamic) | 5-6 GB (static via `.wslconfig`) | See below |
| WSL CPUs | 8 (all) | 6 (reserve 2 for Windows) | Low |
| WSL Swap | 1.0 GB | 2.0 GB | Low |
| `.wslconfig` | Not present | Create with limits | Medium |

#### Recommended `.wslconfig` (Scenario B)

```ini
[wsl2]
memory=6GB
processors=6
swap=2GB
localhostForwarding=true
```

#### Risk Analysis

| Setting | Risk | Mitigation |
|---------|------|------------|
| `memory=6GB` | Windows may become unresponsive if < 2 GB remains | Ensure Windows apps are closed before starting WSL; monitor Windows free RAM |
| `processors=6` | None | Windows still has 2 cores for UI |
| `swap=2GB` | Disk I/O overhead if heavily used | Monitor swap usage; 1 GB may suffice if RAM is sufficient |

#### Alternative: Conservative `.wslconfig` (Scenario A)

```ini
[wsl2]
memory=5GB
processors=6
swap=1GB
localhostForwarding=true
```

**Rationale for 5 GB vs 6 GB:**
- 5 GB leaves ~3 GB for Windows (safer margin)
- 5 GB is sufficient for Xone-Go + monitoring if OpenClaw is stopped
- 6 GB is aggressive but feasible if ALL Windows apps are closed

---

### 3.4 Disk Cleanup

#### Safe to Delete (Temporary Files)

| File | Size | Risk | Rationale |
|------|------|------|-----------|
| `~/.cache/reth/logs/8669409671/reth.log.{1-5}` | ~1.0 GB | **ZERO** | Old rotated logs; not active chain data |
| `ItWorksinMyLocal/bin/besu/.download-besu-latest.tar.gz` | 342 MB | **ZERO** | Downloaded installer archive; Besu already installed |

**Total safe deletion:** ~1.3 GB

#### NOT Safe to Delete (Blockchain Data)

| File/Directory | Size | Reason |
|----------------|------|--------|
| `ItWorksinMyLocal/nodes/*/db/mdbx.dat` | 16+ GB | Active blockchain databases |
| `ItWorksinMyLocal/nodes/10-xone` | 2.3 GB | Xone node data |
| `ItWorksinMyLocal/nodes/xone-test-8669409671` | 1.7 GB | Xone test node data |
| `ItWorksinMyLocal-clean/nodes/*` | 808 MB | Fresh network data |
| Any `chaindata/`, `db/`, `datadir/` | N/A | Blockchain state |

#### Optional Cleanup (Needs User Approval)

| File/Directory | Size | Risk |
|----------------|------|------|
| `~/projects/reth-hegota-study` | 6.3 GB | Research data; confirm not needed |
| `~/projects/xdc-v2-experiment-fixed-02` | 965 MB | Old experiment; confirm not needed |

---

## 4. Xone-Go Testing Readiness Assessment

### 4.1 Workload Definition

**Important:** Xone-Go Phase 2 is NOT equivalent to running 9 blockchain clients. The actual workload is:

| Component | Est. RAM | Est. CPU | Notes |
|-----------|----------|----------|-------|
| 1 Xone-Go follower node | ~800 MB - 1.5 GB | 1-2 cores | Go Ethereum-based client |
| RPC endpoint testing | ~100 MB | Periodic | JSON-RPC calls |
| Monitoring scripts | ~200 MB | Low | `htop`, `prometheus`, custom scripts |
| System overhead | ~500 MB | — | systemd, journald, etc. |
| **Total estimated** | **~1.6 - 2.3 GB** | **2-3 cores** | |

### 4.2 Seven-Day Stability Test Requirements

| Requirement | Current Capability (3.7 GB WSL) | After Optimisation (5-6 GB WSL) |
|-------------|--------------------------------|--------------------------------|
| One Xone-Go follower | ✅ YES (~1.5 GB) | ✅ YES |
| 7-day continuous operation | ⚠️ MARGINAL (swap may be needed) | ✅ YES |
| CPU monitoring | ✅ YES | ✅ YES |
| RAM monitoring | ✅ YES | ✅ YES |
| RPC reliability testing | ✅ YES | ✅ YES |
| Sync testing | ⚠️ MARGINAL (I/O + RAM pressure) | ✅ YES |
| Restart recovery testing | ⚠️ MARGINAL | ✅ YES |
| Concurrent multi-client | ❌ NO | ❌ NO (not required for Phase 2) |

### 4.3 Verdict

| Scenario | 7-Day Test Feasible? | Confidence |
|----------|---------------------|------------|
| **Current state (3.7 GB, no changes)** | ⚠️ MARGINAL — may hit swap/OOM | 40% |
| **Optimised (5 GB WSL, OpenClaw stopped, cache cleared)** | ✅ YES | 85% |
| **Fully optimised (6 GB WSL, Windows apps closed)** | ✅ YES | 95% |

---

## 5. Final Recommendation — Three Scenarios

### Scenario A: Optimise Existing 8 GB Machine (No `.wslconfig`)

| Aspect | Details |
|--------|---------|
| **Actions** | 1. Stop OpenClaw<br>2. Disable unattended-upgrades<br>3. Clear page cache<br>4. Pause non-essential Hermes crons<br>5. Close Windows apps (Chrome, ChatGPT, Telegram) |
| **Cost** | $0 |
| **Expected WSL RAM** | ~4.5 - 5.0 GB (dynamic growth from freed Windows RAM) |
| **Benefit** | Sufficient for Xone-Go Phase 2 |
| **Limitations** | WSL allocation remains dynamic; may shrink if Windows apps reopen |
| **Risks** | MEDIUM — Windows memory pressure could return if user reopens apps |
| **Confidence** | 70% |

### Scenario B: Increase WSL Resource Allocation (`.wslconfig`)

| Aspect | Details |
|--------|---------|
| **Actions** | All Scenario A actions, PLUS:<br>6. Create `C:\Users\bhatg\.wslconfig` with `memory=6GB, processors=6, swap=2GB`<br>7. `wsl --shutdown` from Windows<br>8. Restart WSL |
| **Cost** | $0 |
| **Expected WSL RAM** | 6.0 GB (guaranteed static) |
| **Benefit** | Guaranteed RAM regardless of Windows state; headroom for sync operations |
| **Limitations** | Windows left with only ~2 GB; must keep Windows apps closed |
| **Risks** | MEDIUM — if Windows apps are opened, system may become unresponsive |
| **Confidence** | 90% |

### Scenario C: Move to Dedicated 16 GB Machine or Cloud

| Aspect | Details |
|--------|---------|
| **Actions** | Provision new machine (local or cloud) with 16 GB RAM, 4+ cores, SSD |
| **Cost** | Cloud: ~$50-150/month (AWS t3.xlarge, GCP e2-standard-4, etc.)<br>Local: ~$300-500 one-time (RAM upgrade or new machine) |
| **Expected RAM** | 12-14 GB available for WSL/testing |
| **Benefit** | Massive headroom; can run multiple clients; no resource contention |
| **Limitations** | Additional cost; setup time; network latency if cloud |
| **Risks** | LOW — technical risk minimal; financial cost is the concern |
| **Confidence** | 99% |

### Comparison Matrix

| Factor | A: Optimise 8 GB | B: `.wslconfig` 6 GB | C: 16 GB Machine |
|--------|------------------|----------------------|------------------|
| **Cost** | $0 | $0 | $50-500 |
| **Setup time** | 15 min | 30 min | 1-4 hours |
| **RAM available** | ~4.5-5 GB | 6 GB (guaranteed) | 12-14 GB |
| **7-day test success** | 70% | 90% | 99% |
| **Multi-client future** | ❌ No | ❌ No | ✅ Yes |
| **Windows usability during test** | ⚠️ Limited | ⚠️ Very limited | ✅ Unaffected |
| **Reversibility** | Easy | Easy | N/A |
| **Risk of failure** | Medium | Low-Medium | Very low |

---

## 6. Recommended Implementation Sequence

### Phase 1: Zero-Risk Optimisations (No Restart Required)

| Step | Action | Est. Time | Approval Needed |
|------|--------|-----------|-----------------|
| 1.1 | Verify no blockchain clients running | 1 min | No |
| 1.2 | Stop OpenClaw gateway (`kill 373`) | 1 min | **YES** |
| 1.3 | Disable unattended-upgrades | 1 min | **YES** |
| 1.4 | Pause Hermes cron jobs | 1 min | **YES** |
| 1.5 | Clear page cache | 1 min | **YES** |
| 1.6 | Verify RAM with `free -h` | 1 min | No |

### Phase 2: Windows Memory Cleanup (Manual)

| Step | Action | Est. Time | Approval Needed |
|------|--------|-----------|-----------------|
| 2.1 | Close Chrome tabs | 2 min | **YES** (user action) |
| 2.2 | Close ChatGPT Classic | 1 min | **YES** (user action) |
| 2.3 | Close Telegram | 1 min | **YES** (user action) |
| 2.4 | Close BingWallpaper | 1 min | **YES** (user action) |
| 2.5 | Verify Windows free RAM | 1 min | No |

### Phase 3: WSL Reconfiguration (Requires WSL Restart)

| Step | Action | Est. Time | Approval Needed |
|------|--------|-----------|-----------------|
| 3.1 | Create `.wslconfig` with `memory=6GB` | 2 min | **YES** |
| 3.2 | Shutdown WSL (`wsl --shutdown`) | 1 min | **YES** |
| 3.3 | Restart WSL | 1 min | **YES** |
| 3.4 | Verify WSL RAM with `free -h` | 1 min | No |
| 3.5 | Restart Xone-Go test environment | 5 min | **YES** |

### Phase 4: Pre-Test Validation

| Step | Action | Est. Time | Approval Needed |
|------|--------|-----------|-----------------|
| 4.1 | Start Xone-Go follower | 2 min | **YES** |
| 4.2 | Monitor RAM/CPU for 1 hour | 1 hour | No |
| 4.3 | Verify RPC responsiveness | 5 min | No |
| 4.4 | Begin 7-day stability test | — | **YES** |

---

## 7. Approval Requirements

### Required Approvals

| # | Approval | Scope | Risk Level |
|---|----------|-------|------------|
| 1 | Stop OpenClaw gateway | Process kill | LOW |
| 2 | Disable unattended-upgrades | Service mask | VERY LOW |
| 3 | Pause Hermes cron jobs | Cron pause | LOW |
| 4 | Clear page cache | Cache drop | ZERO |
| 5 | Close Windows applications | User action | LOW |
| 6 | Create `.wslconfig` | File creation | MEDIUM |
| 7 | Restart WSL | WSL shutdown | MEDIUM |
| 8 | Delete old Reth logs | File deletion | ZERO |
| 9 | Delete Besu installer archive | File deletion | ZERO |
| 10 | Start Xone-Go test | Process start | LOW |

### Explicit Non-Approvals (Will NOT Do Without Separate Approval)

- ❌ Delete any blockchain database (`mdb x.dat`, `chaindata/`, etc.)
- ❌ Stop or restart any blockchain node
- ❌ Modify chain 8669409671 or chain 20118 configuration
- ❌ Delete source code or git repositories
- ❌ Install or uninstall packages
- ❌ Modify system configuration files (except `.wslconfig`)

---

## 8. Risks and Precautions

### Technical Risks

| Risk | Probability | Impact | Mitigation |
|------|-------------|--------|------------|
| WSL OOM during test | Medium | Test failure | Ensure 6 GB allocation; monitor with `free -h` |
| Windows becomes unresponsive | Low-Medium | User cannot work | Keep ~2 GB free on Windows; close all non-essential apps |
| Xone-Go crashes due to insufficient RAM | Low | Test restart | Start with 5 GB; increase if needed |
| Page cache clearing causes I/O stall | Very low | Temporary slowdown | Run `sync` before `drop_caches` |
| OpenClaw data loss | Very low | AI agent state lost | Verify no active OpenClaw sessions before stopping |

### Operational Risks

| Risk | Probability | Impact | Mitigation |
|------|-------------|--------|------------|
| User reopens Windows apps during test | Medium | WSL RAM shrinks | Use `.wslconfig` to pin 6 GB |
| Windows Update triggers during test | Low | RAM/CPU spike | Disable unattended-upgrades; pause Windows Update |
| Power outage / machine reboot | Low | Test interruption | Use UPS if available; document recovery procedure |

---

## 9. Current Status

**This document is a PLAN ONLY. No changes have been applied.**

**Awaiting approval for:**
- Phase 1 (zero-risk optimisations)
- Phase 2 (Windows memory cleanup)
- Phase 3 (WSL reconfiguration)
- Phase 4 (test start)

**Next action:** User reviews and approves/rejects each phase.

---

*End of report.*
