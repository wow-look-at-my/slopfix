tests:
	- desc: a stub stands for git
	  inputs:
		files:
			git.sh: |
				#!/usr/bin/env bash
				# Stands for git. A clone fails as a network does.
				if [[ "$1" == clone ]]; then
					exit 128
				fi
	  cmd: |
		bash {inputs.git.sh} clone
	  exit: 128
