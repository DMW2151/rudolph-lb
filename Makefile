DURATION := 120
RESULTS  := results

define run
	$(2) WRK_DURATION=$(DURATION) docker compose up --build --abort-on-container-exit
	mkdir -p $(RESULTS)
	docker compose logs wrk > $(RESULTS)/$(1).txt
	docker compose rm -fsv proxy wrk backend-1 backend-2 backend-3 backend-4
endef

.PHONY: ramp-zipf ramp-zipf-hash ramp-lambda bench-open bench-closed

ramp-zipf: DURATION = 720
ramp-zipf:
	$(call run,zipf-ramp,PROXY_STRATEGY=rudolph PROXY_C=64 WRK_ZIPF_MODE=ramp)

ramp-zipf-hash: DURATION = 720
ramp-zipf-hash:
	$(call run,zipf-ramp-hash,PROXY_STRATEGY=hash WRK_ZIPF_MODE=ramp)

ramp-lambda: DURATION = 720
ramp-lambda:
	$(call run,ramp-lambda-0,     PROXY_STRATEGY=rudolph PROXY_C=64 WRK_ZIPF_MODE=ramp PROXY_SHIFT_PENALTY=0)
	$(call run,ramp-lambda-0.125, PROXY_STRATEGY=rudolph PROXY_C=64 WRK_ZIPF_MODE=ramp PROXY_SHIFT_PENALTY=0.125)
	$(call run,ramp-lambda-0.5,   PROXY_STRATEGY=rudolph PROXY_C=64 WRK_ZIPF_MODE=ramp PROXY_SHIFT_PENALTY=0.5)
	$(call run,ramp-lambda-2,     PROXY_STRATEGY=rudolph PROXY_C=64 WRK_ZIPF_MODE=ramp PROXY_SHIFT_PENALTY=2)
	$(call run,ramp-lambda-8,     PROXY_STRATEGY=rudolph PROXY_C=64 WRK_ZIPF_MODE=ramp PROXY_SHIFT_PENALTY=8)

bench-closed:
	$(call run,bench-hash,PROXY_STRATEGY=hash)
	$(call run,bench-rudolph,PROXY_STRATEGY=rudolph)
	$(call run,bench-rr,PROXY_STRATEGY=rr)

WRK_RATE ?= 6000
bench-open:
	$(call run,bench-hash,PROXY_STRATEGY=hash WRK_RATE=$(WRK_RATE))
	$(call run,bench-rudolph,PROXY_STRATEGY=rudolph WRK_RATE=$(WRK_RATE))
	$(call run,bench-rr,PROXY_STRATEGY=rr WRK_RATE=$(WRK_RATE))
