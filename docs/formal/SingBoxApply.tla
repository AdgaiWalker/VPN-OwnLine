---- MODULE SingBoxApply ----
\* TLA+ formal specification of OwnLine's two-phase dual-signed manifest commit
\* and crash-recovery protocol (Invariant I1: VerifyLocal never bricks after SIGKILL).
EXTENDS Naturals

CONSTANTS OldCfg, NewCfg

VARIABLES
    pc,          \* "idle" | "dual_written" | "cfg_swapped" | "committed" | "crashed"
    liveCfg,     \* OldCfg | NewCfg
    provCur,     \* signed primary hash in .evergreen-provenance.json
    provPrev     \* optional signed previous hash ("" when single-signed)

vars == <<pc, liveCfg, provCur, provPrev>>

Init ==
    /\ pc = "idle"
    /\ liveCfg = OldCfg
    /\ provCur = OldCfg
    /\ provPrev = ""

\* Phase 1: Atomically write dual-signed manifest (accepting both NewCfg and OldCfg)
WriteDualManifest ==
    /\ pc = "idle"
    /\ provCur' = NewCfg
    /\ provPrev' = OldCfg
    /\ pc' = "dual_written"
    /\ UNCHANGED liveCfg

\* Phase 2: Atomically rename live config.json to NewCfg
SwapConfig ==
    /\ pc = "dual_written"
    /\ liveCfg' = NewCfg
    /\ pc' = "cfg_swapped"
    /\ UNCHANGED <<provCur, provPrev>>

\* Phase 3: Restart succeeds -> atomically commit clean single-hash manifest
CommitSingleManifest ==
    /\ pc = "cfg_swapped"
    /\ provCur' = NewCfg
    /\ provPrev' = ""
    /\ pc' = "committed"
    /\ UNCHANGED liveCfg

\* Rollback on restart failure: restore liveCfg and prior single-hash manifest
Rollback ==
    /\ pc = "cfg_swapped"
    /\ liveCfg' = OldCfg
    /\ provCur' = OldCfg
    /\ provPrev' = ""
    /\ pc' = "idle"

\* Crash (SIGKILL / power loss) may occur at ANY step
Crash ==
    /\ pc \in {"idle", "dual_written", "cfg_swapped", "committed"}
    /\ pc' = "crashed"
    /\ UNCHANGED <<liveCfg, provCur, provPrev>>

Next ==
    \/ WriteDualManifest
    \/ SwapConfig
    \/ CommitSingleManifest
    \/ Rollback
    \/ Crash

Spec == Init /\ [][Next]_vars

\* Safety Invariant I1: In EVERY reachable state (including every crash state),
\* provenance.VerifyLocal(liveCfg, provCur, provPrev) MUST succeed.
VerifyLocalOK ==
    \/ liveCfg = provCur
    \/ (provPrev # "" /\ liveCfg = provPrev)

Safety == VerifyLocalOK
====
