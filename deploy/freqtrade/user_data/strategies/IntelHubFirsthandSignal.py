import os
import time
import requests
from freqtrade.strategy import IStrategy
from pandas import DataFrame
import talib.abstract as ta


class IntelHubFirsthandSignal(IStrategy):
    """
    Event- and flow-driven strategy combining local IntelHub crypto capital signals
    (OKX taker net inflow + negative/moderate funding + Hyperliquid OI) with EMA confirmation.
    """

    INTERFACE_VERSION = 3
    timeframe = "15m"
    can_short = False

    minimal_roi = {"0": 0.06, "120": 0.025}
    stoploss = -0.04
    trailing_stop = True
    trailing_stop_positive = 0.012
    trailing_stop_positive_offset = 0.022
    trailing_only_offset_is_reached = True

    _cached_bias = {}
    _cache_ts = 0.0

    def _fetch_capital_bias(self) -> dict:
        now = time.time()
        if now - self._cache_ts < 60 and self._cached_bias:
            return self._cached_bias
        url = os.environ.get("INTELHUB_CAPITAL_CRYPTO_URL", "http://127.0.0.1:8787/api/v1/capital/crypto/overview")
        tok = os.environ.get("INTEL_API_TOKEN", "")
        headers = {"Authorization": f"Bearer {tok}"} if tok else {}
        try:
            resp = requests.get(url, headers=headers, timeout=3)
            if resp.ok:
                data = resp.json()
                bias = {}
                for it in data.get("items") or []:
                    sym = str(it.get("symbol", "")).upper()
                    if sym:
                        bias[sym] = it
                self._cached_bias = bias
                self._cache_ts = now
        except Exception:
            pass
        return self._cached_bias

    def populate_indicators(self, dataframe: DataFrame, metadata: dict) -> DataFrame:
        dataframe["ema_20"] = ta.EMA(dataframe, timeperiod=20)
        dataframe["ema_50"] = ta.EMA(dataframe, timeperiod=50)
        dataframe["rsi"] = ta.RSI(dataframe, timeperiod=14)
        dataframe["vol_ma20"] = dataframe["volume"].rolling(window=20).mean()
        return dataframe

    def populate_entry_trend(self, dataframe: DataFrame, metadata: dict) -> DataFrame:
        is_backtest = bool(self.dp and self.dp.runmode.value in ("backtest", "hyperopt"))
        if is_backtest:
            # Backtesting proxy: strong positive taker candle + volume surge + EMA uptrend
            flow_cond = (dataframe["close"] > dataframe["open"]) & (
                dataframe["volume"] > dataframe["vol_ma20"] * 1.2
            )
        else:
            base_coin = metadata["pair"].split("/")[0].upper()
            snap = self._fetch_capital_bias().get(base_coin, {})
            taker_net = float(snap.get("okx_taker_net_usd", 0.0) or 0.0)
            funding_ann = float(snap.get("okx_funding_annual", 0.0) or 0.0)
            if not ((taker_net > 0 and funding_ann < 35.0) or (funding_ann <= -10.0)):
                return dataframe
            flow_cond = dataframe["volume"] > 0

        dataframe.loc[
            (
                flow_cond
                & (dataframe["close"] > dataframe["ema_20"])
                & (dataframe["ema_20"] > dataframe["ema_50"])
                & (dataframe["rsi"] > 45)
                & (dataframe["rsi"] < 68)
                & (dataframe["volume"] > 0)
            ),
            "enter_long",
        ] = 1
        return dataframe

    def populate_exit_trend(self, dataframe: DataFrame, metadata: dict) -> DataFrame:
        dataframe.loc[
            (dataframe["close"] < dataframe["ema_50"]) | (dataframe["rsi"] > 78),
            "exit_long",
        ] = 1
        return dataframe
