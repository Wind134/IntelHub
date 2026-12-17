from freqtrade.strategy import IStrategy
from pandas import DataFrame
import talib.abstract as ta


class MultiTimeframeTrendBreakout(IStrategy):
    """
    Trend-following breakout strategy inspired by open-source GitHub quantitative templates
    (EMA ribbon alignment + ADX trend filter + Donchian high breakout + ATR-aware trailing stop).
    """

    INTERFACE_VERSION = 3
    timeframe = "1h"
    can_short = False

    minimal_roi = {
        "0": 0.09,
        "240": 0.045,
        "720": 0.02,
    }
    stoploss = -0.05
    trailing_stop = True
    trailing_stop_positive = 0.015
    trailing_stop_positive_offset = 0.03
    trailing_only_offset_is_reached = True

    def populate_indicators(self, dataframe: DataFrame, metadata: dict) -> DataFrame:
        dataframe["ema_20"] = ta.EMA(dataframe, timeperiod=20)
        dataframe["ema_50"] = ta.EMA(dataframe, timeperiod=50)
        dataframe["ema_200"] = ta.EMA(dataframe, timeperiod=200)
        dataframe["adx"] = ta.ADX(dataframe, timeperiod=14)
        dataframe["rsi"] = ta.RSI(dataframe, timeperiod=14)
        dataframe["donchian_high"] = dataframe["high"].rolling(window=20).max().shift(1)
        dataframe["vol_ma20"] = dataframe["volume"].rolling(window=20).mean()
        return dataframe

    def populate_entry_trend(self, dataframe: DataFrame, metadata: dict) -> DataFrame:
        dataframe.loc[
            (
                (dataframe["ema_20"] > dataframe["ema_50"])
                & (dataframe["ema_50"] > dataframe["ema_200"])
                & (dataframe["adx"] > 22)
                & (dataframe["close"] > dataframe["donchian_high"])
                & (dataframe["volume"] > dataframe["vol_ma20"] * 1.15)
                & (dataframe["rsi"] < 75)
            ),
            "enter_long",
        ] = 1
        return dataframe

    def populate_exit_trend(self, dataframe: DataFrame, metadata: dict) -> DataFrame:
        dataframe.loc[
            (
                (dataframe["close"] < dataframe["ema_20"])
                & (dataframe["rsi"] < 46)
            ),
            "exit_long",
        ] = 1
        return dataframe
