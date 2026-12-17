from freqtrade.strategy import IStrategy, IntParameter
from pandas import DataFrame
import talib.abstract as ta


class FundingRateMeanReversion(IStrategy):
    """
    Mean-reversion futures/spot strategy targeting oversold panic bounces when price touches lower Bollinger
    Band with low RSI, paired with tight hard stoploss for funding-squeeze reversals.
    """

    INTERFACE_VERSION = 3
    timeframe = "15m"
    can_short = False

    minimal_roi = {
        "0": 0.045,
        "60": 0.025,
        "180": 0.01,
    }
    stoploss = -0.04
    trailing_stop = True
    trailing_stop_positive = 0.012
    trailing_stop_positive_offset = 0.024
    trailing_only_offset_is_reached = True

    rsi_buy = IntParameter(22, 38, default=30, space="buy")
    rsi_sell = IntParameter(64, 80, default=72, space="sell")

    def populate_indicators(self, dataframe: DataFrame, metadata: dict) -> DataFrame:
        dataframe["rsi"] = ta.RSI(dataframe, timeperiod=14)
        bb = ta.BBANDS(dataframe, timeperiod=20, nbdevup=2.0, nbdevdn=2.0)
        dataframe["bb_lower"] = bb["lowerband"]
        dataframe["bb_mid"] = bb["middleband"]
        dataframe["ema_200"] = ta.EMA(dataframe, timeperiod=200)
        return dataframe

    def populate_entry_trend(self, dataframe: DataFrame, metadata: dict) -> DataFrame:
        dataframe.loc[
            (
                (dataframe["rsi"] <= self.rsi_buy.value)
                & (dataframe["close"] < dataframe["bb_lower"])
                & (dataframe["volume"] > 0)
            ),
            "enter_long",
        ] = 1
        return dataframe

    def populate_exit_trend(self, dataframe: DataFrame, metadata: dict) -> DataFrame:
        dataframe.loc[
            (
                (dataframe["rsi"] >= self.rsi_sell.value)
                | (dataframe["close"] > dataframe["bb_mid"] * 1.015)
            ),
            "exit_long",
        ] = 1
        return dataframe
