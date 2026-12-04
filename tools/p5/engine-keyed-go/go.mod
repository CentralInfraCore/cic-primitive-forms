module enginekeyed

go 1.25

require github.com/CentralInfraCore/cic-primitive-engine/go v0.0.0

// WP-4 L2: the engine is the oracle. CI puts the pinned engine checkout at upstream/cic-primitive-engine (testdata/p5/l2-engine-pin.txt).
replace github.com/CentralInfraCore/cic-primitive-engine/go => ../../../upstream/cic-primitive-engine/go
