@echo off
setlocal
pushd "%~dp0" || exit /b 1
go -C go-backend test -count=1 ./... || goto failed
python -B -m unittest discover -s python-ml/src -v || goto failed
python -B -m unittest discover -s python-parser/src -v || goto failed
node --test frontend-service/tests/*.test.mjs || goto failed
popd
exit /b 0

:failed
popd
exit /b 1
