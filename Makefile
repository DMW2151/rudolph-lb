DURATION := 120
RESULTS  := results

define run
	$(2) WRK_DURATION=$(DURATION) docker compose up --build --abort-on-container-exit
	mkdir -p $(RESULTS)
	docker compose logs wrk > $(RESULTS)/$(1).txt
	docker compose rm -fsv proxy wrk backend-1 backend-2 backend-3 backend-4
endef

.PHONY: ramp-zipf ramp-zipf-comparison comparison

ramp-zipf: DURATION = 720
ramp-zipf:
	$(call run,zipf-ramp, PROXY_STRATEGY=lpt PROXY_C=64 WRK_ZIPF_MODE=ramp)

ramp-zipf-hash: DURATION = 720
ramp-zipf-hash:
	$(call run,zipf-ramp-hash, PROXY_STRATEGY=hash WRK_ZIPF_MODE=ramp)

comparison:
	$(call run,static-hash,PROXY_STRATEGY=hash)
	sleep 30
	$(call run,lpt,PROXY_STRATEGY=lpt)
	sleep 30
	$(call run,round-robin,PROXY_STRATEGY=rr)
