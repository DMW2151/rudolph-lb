# Rudolph: An In-Process Auto Sharder

Hashing-based load balancing algorithms work well when load is uniform, but break down when traffic has shifting hotspots. Rudolph is a lightweight auto sharder that runs inside the gateway itself; it hashes keys into bins and shifts the mapping of bin-to-server responsibility by updating a rotation parameter. Compared to static hashing, very preliminary tests show that Rudolph improves throughput by ~11% and p99 latency by ~18% for specific workloads with shifting hotspots.

Full write-up: [morespinach.xyz/auto_load_balancing.html](https://www.morespinach.xyz/auto_load_balancing.html)
